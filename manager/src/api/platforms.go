package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"gorm.io/gorm"
)

// Platform logistics: the manager's copy of what every server's platforms hold.
//
// The mod reads and emits; the manager stores, diffs and decides. Two paths feed the
// store: the periodic pushes (see control/outbound.lua) and a resync, which asks a server
// for a fresh dump over RCON through the node. Nothing here mutates a real platform: a
// resync only sends differences to a planet's copy, and the mod applies them.

type platformMeta struct {
	Index       uint32              `json:"index"`
	Name        string              `json:"name"`
	State       string              `json:"state"`
	Location    string              `json:"location,omitempty"`
	Connection  string              `json:"connection,omitempty"`
	Distance    float64             `json:"distance,omitempty"`
	Paused      bool                `json:"paused,omitempty"`
	Hub         uint32              `json:"hub,omitempty"`
	Bays        *int                `json:"bays,omitempty"`
	Weight      *float64            `json:"weight,omitempty"`
	Asteroids   *int                `json:"asteroids,omitempty"`
	Other       *int                `json:"other,omitempty"`
	Layout      string              `json:"layout,omitempty"`
	Requests    platformRequestList `json:"requests,omitempty"`
	RequestHash uint32              `json:"request_hash,omitempty"`
}

type platformItem struct {
	Item    string `json:"item"`
	Quality string `json:"quality"`
	Count   int64  `json:"count"`
}

type platformRequest struct {
	Item     string `json:"item"`
	Quality  string `json:"quality"`
	Count    int64  `json:"count"`
	MaxCount int64  `json:"max_count,omitempty"`

	// The filter's source. In 2.1 a request names where it comes from: a planet, a platform
	// or both. The connector mirror forces it per group, so an edit that sets "all" is
	// rewritten rather than honoured.
	RequestFrom          string `json:"request_from,omitempty"`
	ImportFrom           string `json:"import_from,omitempty"`
	MinimumDeliveryCount *int   `json:"minimum_delivery_count,omitempty"`
}

// Factorio's JSON encoder writes an empty table as {}, not []. Every list that can be
// empty accepts both shapes, as the event and research handlers already do.
type platformItemList []platformItem

func (list *platformItemList) UnmarshalJSON(raw []byte) error {
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		*list = nil
		return nil
	}
	return json.Unmarshal(raw, (*[]platformItem)(list))
}

type platformRequestList []platformRequest

func (list *platformRequestList) UnmarshalJSON(raw []byte) error {
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		*list = nil
		return nil
	}
	return json.Unmarshal(raw, (*[]platformRequest)(list))
}

type platformMetaList []platformMeta

func (list *platformMetaList) UnmarshalJSON(raw []byte) error {
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		*list = nil
		return nil
	}
	return json.Unmarshal(raw, (*[]platformMeta)(list))
}

type platformDump struct {
	Instance string `json:"instance"`
	Platform struct {
		Index uint32 `json:"index"`
		Name  string `json:"name"`
	} `json:"platform"`
	Cursor      int                 `json:"cursor"`
	Next        int                 `json:"next"`
	Total       int                 `json:"total"`
	Done        bool                `json:"done"`
	Hash        uint32              `json:"hash"`
	Weight      *float64            `json:"weight,omitempty"`
	Cargo       platformItemList    `json:"cargo"`
	Requests    platformRequestList `json:"requests"`
	RequestHash uint32              `json:"request_hash"`
	OK          bool                `json:"ok"`
	Error       string              `json:"error"`
}

type platformCopy struct {
	Meta     platformMeta
	Cargo    []platformItem
	Requests []platformRequest
	Hash     uint32
	Updated  time.Time
}

type hubAssembly struct {
	index    uint32
	hash     uint32
	pages    map[int][]platformItem
	requests []platformRequest
	at       time.Time
}

type platformStore struct {
	mu sync.RWMutex
	db *gorm.DB

	// Keyed by platform name, not index: a copy is created with the real name but the game
	// assigns it a new index, so an index match across servers would compare the wrong
	// platforms.
	instances  map[string]map[string]*platformCopy
	audits     map[string]map[string]int64
	auditDiff  map[string]map[string]int64
	auditAt    map[string]time.Time
	auditParts map[string]map[int]map[string]int64
	updated    map[string]time.Time
	epoch      map[string]string
	seq        map[string]uint64
	assembling map[string]*hubAssembly
	dirty      bool
}

var platformState = &platformStore{
	instances:  map[string]map[string]*platformCopy{},
	audits:     map[string]map[string]int64{},
	auditDiff:  map[string]map[string]int64{},
	auditAt:    map[string]time.Time{},
	auditParts: map[string]map[int]map[string]int64{},
	updated:    map[string]time.Time{},
	epoch:      map[string]string{},
	seq:        map[string]uint64{},
	assembling: map[string]*hubAssembly{},
}

func (s *platformStore) copies(instance string) map[string]*platformCopy {
	copies, known := s.instances[instance]
	if !known {
		copies = map[string]*platformCopy{}
		s.instances[instance] = copies
	}
	return copies
}

func platformKey(name string, index uint32) string {
	if name == "" {
		return fmt.Sprintf("#%d", index)
	}
	// The name alone is not unique: the fleet has several platforms with the same name.
	// The game's index is unique within a server, and a copy keeps the name but gets its
	// own index, so this key identifies one platform on one server. Cross-server pairing
	// is by name and order, in resyncFleet.
	return fmt.Sprintf("%s#%d", name, index)
}

func mergePlatformMeta(copy *platformCopy, entry platformMeta) {
	old := copy.Meta
	if entry.Bays == nil {
		entry.Bays = old.Bays
	}
	if entry.Layout == "" {
		entry.Layout = old.Layout
	}
	if entry.Asteroids == nil {
		entry.Asteroids = old.Asteroids
	}
	if entry.Other == nil {
		entry.Other = old.Other
	}
	if entry.RequestHash == 0 {
		entry.RequestHash = old.RequestHash
	}
	if entry.Requests != nil {
		copy.Requests = entry.Requests
	} else if entry.RequestHash == 5381 {
		// The empty-request hash: the hub really has no requests. Without this a
		// stale list survived every meta refresh.
		copy.Requests = nil
	}
	copy.Meta = entry
	copy.Updated = time.Now().UTC()
}

func (s *platformStore) ingestMeta(instance string, entries []platformMeta) {
	if instance == "" {
		return
	}

	// A meta push is the whole list for that server, so it also says what is gone: a
	// platform destroyed since the last push, or a copy from an earlier boot. Rebuild the
	// map and carry over the cargo of the entries that are still there, rather than adding
	// to a map nothing ever prunes.
	next := make(map[string]*platformCopy, len(entries))
	for _, entry := range entries {
		key := platformKey(entry.Name, entry.Index)
		copy := s.copies(instance)[key]
		if copy == nil {
			copy = &platformCopy{}
		}
		mergePlatformMeta(copy, entry)
		next[key] = copy
	}
	s.instances[instance] = next
	s.updated[instance] = time.Now().UTC()
	s.dirty = true
}

// ingestMetaPartial merges only the platforms the mod sent. A change-driven push must not
// prune every platform it did not mention; the periodic full meta is what does that.
func (s *platformStore) ingestMetaPartial(instance string, entries []platformMeta) {
	if instance == "" {
		return
	}
	copies := s.copies(instance)
	for _, entry := range entries {
		key := platformKey(entry.Name, entry.Index)
		copy := copies[key]
		if copy == nil {
			copy = &platformCopy{}
		}
		mergePlatformMeta(copy, entry)
		copies[key] = copy
	}
	s.updated[instance] = time.Now().UTC()
	s.dirty = true
}

// ingestPositions carries the continuous position stream into the same store the meta
// uses. The meta no longer carries distance; this is where the manager gets it.
func (s *platformStore) ingestPositions(instance string, entries []platformMeta) {
	if instance == "" {
		return
	}
	copies := s.copies(instance)
	for _, entry := range entries {
		key := platformKey(entry.Name, entry.Index)
		copy := copies[key]
		if copy == nil {
			copy = &platformCopy{}
			copies[key] = copy
		}
		copy.Meta.Index = entry.Index
		copy.Meta.Name = entry.Name
		copy.Meta.State = entry.State
		copy.Meta.Location = entry.Location
		copy.Meta.Connection = entry.Connection
		copy.Meta.Distance = entry.Distance
		copy.Meta.Paused = entry.Paused
		copy.Updated = time.Now().UTC()
	}
	s.updated[instance] = time.Now().UTC()
	s.dirty = true
}

func (s *platformStore) ingestDump(dump platformDump) {
	instance := dump.Instance
	index := dump.Platform.Index
	if instance == "" || index == 0 {
		return
	}

	key := fmt.Sprintf("%s|%s|%d", instance, platformKey(dump.Platform.Name, index), dump.Hash)
	assembly := s.assembling[key]
	if dump.Cursor == 0 || assembly == nil {
		assembly = &hubAssembly{index: index, hash: dump.Hash, pages: map[int][]platformItem{}}
		s.assembling[key] = assembly
	}
	assembly.at = time.Now().UTC()
	assembly.pages[dump.Cursor] = append([]platformItem(nil), dump.Cargo...)
	if dump.Requests != nil {
		assembly.requests = append([]platformRequest(nil), dump.Requests...)
	}

	// Drop a dump nobody finished. A missing page is a lost datagram; the next scheduled
	// dump (or a resync) sends it again rather than leaving half a hub in the store.
	for other, stale := range s.assembling {
		if time.Since(stale.at) > 30*time.Second {
			delete(s.assembling, other)
		}
	}

	if !dump.Done {
		s.dirty = true
		return
	}

	cursors := make([]int, 0, len(assembly.pages))
	for cursor := range assembly.pages {
		cursors = append(cursors, cursor)
	}
	sort.Ints(cursors)

	cargo := []platformItem{}
	for _, cursor := range cursors {
		cargo = append(cargo, assembly.pages[cursor]...)
	}

	copy := s.copies(instance)[platformKey(dump.Platform.Name, index)]
	if copy == nil {
		copy = &platformCopy{}
		s.copies(instance)[platformKey(dump.Platform.Name, index)] = copy
	}
	if copy.Meta.Index == 0 {
		copy.Meta.Index = index
		copy.Meta.Name = dump.Platform.Name
	}
	if assembly.requests != nil {
		copy.Requests = assembly.requests
	}
	copy.Cargo = cargo
	copy.Hash = dump.Hash
	copy.Updated = time.Now().UTC()
	delete(s.assembling, key)

	log.Printf("[%s]: udp platform_hub_dump %s (%d stacks)",
		instance, platformKey(dump.Platform.Name, index), len(cargo))
	// A copy that differs from space here is only logged; the aggregate audit is the one
	// that repairs, so a pod in flight cannot make the hub stream fight itself.
	if instance != "space" {
		if real := s.instances["space"][platformKey(dump.Platform.Name, index)]; real != nil {
			if diff := diffItems(real.Cargo, cargo); len(diff) > 0 {
				log.Printf("[%s]: platform cargo differs from space (%d stacks)", instance, len(diff))
			}
		}
	}

	s.updated[instance] = time.Now().UTC()
	s.dirty = true
}

func (s *platformStore) ingestAuditPage(instance string, chunk, chunks int, totals map[string]int64) {
	if chunks <= 1 {
		s.ingestAudit(instance, totals)
		return
	}

	if s.auditParts == nil {
		s.auditParts = map[string]map[int]map[string]int64{}
	}
	key := fmt.Sprintf("%s|%d", instance, chunks)
	pages := s.auditParts[key]
	if pages == nil {
		pages = map[int]map[string]int64{}
		s.auditParts[key] = pages
	}
	pages[chunk] = totals
	log.Printf("[%s]: udp platform_audit page %d/%d (%d stacks)", instance, chunk, chunks, len(totals))

	if len(pages) < chunks {
		return
	}

	all := map[string]int64{}
	for index := 1; index <= chunks; index++ {
		for key, value := range pages[index] {
			all[key] = value
		}
	}
	delete(s.auditParts, key)
	s.ingestAudit(instance, all)
}

func (s *platformStore) ingestAudit(instance string, totals map[string]int64) {
	if instance == "" {
		return
	}
	s.audits[instance] = totals
	s.auditAt[instance] = time.Now().UTC()
	log.Printf("[%s]: udp platform_audit (%d stacks)", instance, len(totals))
	if instance != "space" {
		space := s.audits["space"]
		diff := auditDifference(totals, space)
		s.auditDiff[instance] = diff
		if len(diff) > 0 {
			log.Printf("[%s]: udp platform_audit mismatch vs space (%d stacks)", instance, len(diff))
			requestAutoResync(instance)
		}
	}
	s.updated[instance] = time.Now().UTC()
	s.dirty = true
}

// handlePlatformUDP is called for every datagram; it picks out the platform kinds and
// leaves the rest to the existing handlers.
func handlePlatformUDP(raw []byte) {
	var head struct {
		Kind     string `json:"kind"`
		Instance string `json:"instance"`
		Origin   string `json:"origin"`
		Epoch    string `json:"origin_epoch"`
		Seq      uint64 `json:"seq"`
	}
	if err := json.Unmarshal(raw, &head); err != nil || head.Kind == "" {
		return
	}
	instance := head.Instance
	if instance == "" {
		instance = head.Origin
	}

	switch head.Kind {
	case "connector_state", "connector_pod", "connector_deleted":
		// The connector mirror: one platform per planet, both sides writable, applied to
		// the counterpart and verified by the hub weight.
		handleConnectorUDP(head.Kind, raw)

	case "platform_meta":
		var payload struct {
			Platforms platformMetaList `json:"platforms"`
			Partial   bool             `json:"partial"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return
		}
		platformState.mu.Lock()
		platformState.touchEpoch(instance, head.Epoch, head.Seq)
		if payload.Partial {
			platformState.ingestMetaPartial(instance, []platformMeta(payload.Platforms))
		} else {
			platformState.ingestMeta(instance, []platformMeta(payload.Platforms))
		}
		platformState.mu.Unlock()

	case "platform_positions":
		var payload struct {
			Platforms platformMetaList `json:"platforms"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return
		}
		platformState.mu.Lock()
		platformState.touchEpoch(instance, head.Epoch, head.Seq)
		platformState.ingestPositions(instance, []platformMeta(payload.Platforms))
		platformState.mu.Unlock()

	case "platform_hub_dump":
		var dump platformDump
		if err := json.Unmarshal(raw, &dump); err != nil {
			return
		}
		if dump.Instance == "" {
			dump.Instance = instance
		}
		platformState.mu.Lock()
		platformState.touchEpoch(instance, head.Epoch, head.Seq)
		platformState.ingestDump(dump)
		platformState.mu.Unlock()

		// A real hub's cargo changed. The copies need the same cargo, or a landing pad
		// cannot be served from them. The full resync did this, but it reads every
		// platform on every server and took over ten minutes; this is one platform.
		if dump.Done && dump.Instance == "space" {
			queueCargoSync(dump.Platform.Name, dump.Platform.Index)
		}

	case "platform_pod":
		handlePlatformPod(raw, instance)

	case "platform_requests":
		// A hub's logistic filters changed. The mod sends the new list with the event, so
		// the copies are repaired directly. The old path answered with a full fleet resync,
		// which reads every instance and can take minutes: a station's requests sat on the
		// real hub while every planet copy stayed empty.
		var payload struct {
			Name     string            `json:"name"`
			Index    uint32            `json:"index"`
			Requests []platformRequest `json:"requests"`
			Bays     *int              `json:"bays"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil || payload.Name == "" {
			return
		}
		if payload.Requests != nil {
			safeGo("platform requests", func() {
				applyRequestsToCopies(instance, payload.Name, payload.Index, payload.Requests, payload.Bays)
			})
		} else {
			requestAutoResync(instance)
		}

	case "platform_create":
		// A planet removed a native platform it should not own. The space server is where
		// real platforms live, so create it there under the same name; the next mirror push
		// turns the planet's platform into a protected copy.
		var payload struct {
			Name     string `json:"name"`
			Location string `json:"location"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil || payload.Name == "" {
			return
		}
		safeGo("platform create", func() {
			createFleetPlatform(instance, payload.Name, payload.Location)
		})

	case "platform_request_moved":
		// A pending request was named on the wrong planet server: that server deleted it and
		// asks us to recreate it on the server that owns the planet, then to ack the move.
		var payload struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Planet      string `json:"planet"`
			StarterPack string `json:"starter_pack"`
			Quality     string `json:"quality"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return
		}
		if payload.ID == "" || payload.Name == "" || payload.Planet == "" {
			log.Printf("[%s]: platform_request_moved is missing a field: %s", instance, string(raw))
			return
		}
		queueRequestMove(requestMove{
			ID:          payload.ID,
			Name:        payload.Name,
			Planet:      payload.Planet,
			StarterPack: payload.StarterPack,
			Quality:     payload.Quality,
			Origin:      instance,
		})

	case "platform_layout":
		// A building was placed or removed on the real platform. Take the layout from the
		// event so the push does not wait for the next full meta, then read the new list
		// now. The planet applies it at its next empty window.
		var payload struct {
			Instance string `json:"instance"`
			Name     string `json:"name"`
			Index    uint32 `json:"index"`
			Bays     *int   `json:"bays"`
			Layout   string `json:"layout"`
		}
		if err := json.Unmarshal(raw, &payload); err == nil {
			where := payload.Instance
			if where == "" {
				where = instance
			}
			platformState.mu.Lock()
			if copies := platformState.instances[where]; copies != nil {
				if copy := copies[platformKey(payload.Name, payload.Index)]; copy != nil {
					if payload.Layout != "" {
						copy.Meta.Layout = payload.Layout
					}
					if payload.Bays != nil {
						copy.Meta.Bays = payload.Bays
					}
					copy.Updated = time.Now().UTC()
				}
			}
			platformState.mu.Unlock()
		}
		go pushPlatforms()

	case "platform_audit":
		var payload struct {
			Totals map[string]int64 `json:"totals"`
			Chunk  int              `json:"chunk"`
			Chunks int              `json:"chunks"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return
		}
		platformState.mu.Lock()
		platformState.touchEpoch(instance, head.Epoch, head.Seq)
		platformState.ingestAuditPage(instance, payload.Chunk, payload.Chunks, payload.Totals)
		platformState.mu.Unlock()
	}
}

// createFleetPlatform asks the space server to create a real platform for one a planet
// found natively. The call is idempotent by name on the space server, and it refuses while
// anybody is connected: the planet mirror sends the request again on its next empty pass.
func createFleetPlatform(source, name, location string) {
	space, known := registry.Get("space")
	if !known {
		return
	}

	var result map[string]any
	err := registry.Post(space, "/call", map[string]any{
		"fn": "platform_create",
		"args": []any{map[string]any{
			"name":     name,
			"location": location,
		}},
	}, &result, nodes.WriteTimeout)
	if err != nil {
		log.Printf("platforms: space could not create %s for %s: %v", name, source, err)
		return
	}

	log.Printf("platforms: space created %s for %s: %v", name, source, result)

	// The space server now has the platform, but the node's platform cache and the planet's
	// native-platform deletion both take a moment to settle. Push once immediately for the
	// common case, then again after the game has advanced a few ticks so the created platform
	// is really in the list and the deleted native one is gone.
	platformsMu.Lock()
	platformsLast = ""
	platformsLastPush = time.Time{}
	platformsMu.Unlock()
	go pushPlatforms()
	go func() {
		time.Sleep(3 * time.Second)
		platformsMu.Lock()
		platformsLast = ""
		platformsLastPush = time.Time{}
		platformsMu.Unlock()
		pushPlatforms()
	}()
}

func (s *platformStore) touchEpoch(instance, epoch string, seq uint64) {
	if instance == "" {
		return
	}
	if epoch != "" && s.epoch[instance] != "" && s.epoch[instance] != epoch {
		// A save restarted. Everything remembered about it is from another run, and the
		// first push after a restart is a full picture anyway.
		delete(s.instances, instance)
		delete(s.audits, instance)
		delete(s.auditDiff, instance)
		delete(s.auditAt, instance)
		delete(s.updated, instance)
		s.dirty = true
	}
	if epoch != "" {
		s.epoch[instance] = epoch
	}
	if seq != 0 {
		s.seq[instance] = seq
	}
}

// viewEntry is one platform as the interface reads it.
type platformViewEntry struct {
	platformMeta
	Cargo    []platformItem    `json:"cargo"`
	Requests []platformRequest `json:"requests"`
	Hash     uint32            `json:"hash"`
	Updated  time.Time         `json:"updated"`
}

type platformView struct {
	Instance     string              `json:"instance"`
	Platforms    []platformViewEntry `json:"platforms"`
	Audit        map[string]int64    `json:"audit,omitempty"`
	AuditDiff    map[string]int64    `json:"audit_diff,omitempty"`
	AuditUpdated time.Time           `json:"audit_updated,omitempty"`
	Updated      time.Time           `json:"updated"`
	Stale        bool                `json:"stale"`
}

func (s *platformStore) liveAuditDiff(instance string, now time.Time) map[string]int64 {
	if instance == "space" {
		return nil
	}
	totals, known := s.audits[instance]
	if !known {
		return nil
	}
	space, known := s.audits["space"]
	if !known {
		return nil
	}
	at, known := s.auditAt[instance]
	if !known || now.Sub(at) > 30*time.Second {
		return nil
	}
	spaceAt, known := s.auditAt["space"]
	if !known || now.Sub(spaceAt) > 30*time.Second {
		return nil
	}
	return auditDifference(totals, space)
}

func (s *platformStore) view() []platformView {
	now := time.Now().UTC()
	instances := make([]string, 0, len(s.instances))
	for instance := range s.instances {
		instances = append(instances, instance)
	}
	sort.Strings(instances)

	out := []platformView{}
	for _, instance := range instances {
		copies := s.instances[instance]
		entries := make([]platformViewEntry, 0, len(copies))
		for _, copy := range copies {
			entries = append(entries, platformViewEntry{
				platformMeta: copy.Meta,
				Cargo:        copy.Cargo,
				Requests:     copy.Requests,
				Hash:         copy.Hash,
				Updated:      copy.Updated,
			})
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].Name != entries[j].Name {
				return entries[i].Name < entries[j].Name
			}
			return entries[i].Index < entries[j].Index
		})

		updated := s.updated[instance]
		out = append(out, platformView{
			Instance:     instance,
			Platforms:    entries,
			Audit:        s.audits[instance],
			AuditDiff:    s.liveAuditDiff(instance, now),
			AuditUpdated: s.auditAt[instance],
			Updated:      updated,
			Stale:        updated.IsZero() || now.Sub(updated) > 30*time.Second,
		})
	}
	return out
}

// PlatformsDetailHandler returns what every server's platforms hold, as the manager knows it.
func PlatformsDetailHandler(w http.ResponseWriter, r *http.Request) {
	instance := strings.TrimSpace(r.URL.Query().Get("instance"))
	platformState.mu.RLock()
	views := platformState.view()
	platformState.mu.RUnlock()
	if instance != "" {
		filtered := views[:0]
		for _, view := range views {
			if view.Instance == instance {
				filtered = append(filtered, view)
			}
		}
		views = filtered
	}
	WriteResponse(w, views)
}

func PlatformsAuditHandler(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	platformState.mu.RLock()
	out := map[string]any{}
	for instance, totals := range platformState.audits {
		entry := map[string]any{
			"totals":  totals,
			"diff":    platformState.liveAuditDiff(instance, now),
			"updated": platformState.auditAt[instance],
		}
		out[instance] = entry
	}
	platformState.mu.RUnlock()
	WriteResponse(w, out)
}

func PlatformsSyncStatusHandler(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	platformState.mu.RLock()
	out := map[string]any{}
	for _, node := range registry.List() {
		updated := platformState.updated[node.ID]
		age := 0.0
		if !updated.IsZero() {
			age = now.Sub(updated).Seconds()
		}
		out[node.ID] = map[string]any{
			"updated":     updated,
			"stale":       updated.IsZero() || age > 30,
			"age_seconds": age,
		}
	}
	platformState.mu.RUnlock()
	WriteResponse(w, out)
}

// PlatformsPage is the platform board. The interface's React bundle predates this
// feature, so the page is self-contained: it reads the same authenticated API and issues
// the same resync call a future page would.
// PlatformsCheckHandler compares every planet copy's live cargo, requests and bay count
// with the space server's current platform data.
func PlatformsCheckHandler(w http.ResponseWriter, r *http.Request) {
	space, known := spaceInstance()
	if !known {
		fail(w, http.StatusConflict, "no space server in the fleet")
		return
	}
	platformState.mu.RLock()
	realGroups := map[string][]platformCopy{}
	for _, copy := range platformState.instances[space.ID] {
		realGroups[copy.Meta.Name] = append(realGroups[copy.Meta.Name], *copy)
	}
	platformState.mu.RUnlock()
	for name := range realGroups {
		group := realGroups[name]
		sort.Slice(group, func(i, j int) bool { return group[i].Meta.Index < group[j].Meta.Index })
	}

	out := []map[string]any{}
	for _, node := range registry.Hosted() {
		// Only a planet holds copies. A custom or editor instance holds none, and its empty
		// answer is a JSON object rather than an array, which this handler cannot read.
		if node.ID == space.ID || node.Kind != "planet" {
			continue
		}
		raw, err := callMod(node, "platform_check")
		if err != nil {
			out = append(out, map[string]any{"instance": node.ID, "error": err.Error()})
			continue
		}
		var copies []struct {
			Name     string            `json:"name"`
			Index    uint32            `json:"index"`
			Bays     *int              `json:"bays"`
			Cargo    []platformItem    `json:"cargo"`
			Requests []platformRequest `json:"requests"`
		}
		if err := json.Unmarshal(raw, &copies); err != nil {
			out = append(out, map[string]any{"instance": node.ID, "error": "unreadable platform_check: " + err.Error()})
			continue
		}
		byName := map[string][]int{}
		for i := range copies {
			byName[copies[i].Name] = append(byName[copies[i].Name], i)
		}
		for name := range byName {
			sort.Slice(byName[name], func(i, j int) bool { return copies[byName[name][i]].Index < copies[byName[name][j]].Index })
		}
		issues := []string{}
		for name, reals := range realGroups {
			have := byName[name]
			for i, real := range reals {
				if i >= len(have) {
					issues = append(issues, name+": missing copy")
					continue
				}
				copy := copies[have[i]]
				if len(diffItems(real.Cargo, copy.Cargo)) > 0 {
					issues = append(issues, name+": cargo mismatch")
				}
				if !sameRequests(real.Requests, copy.Requests) {
					issues = append(issues, name+": request mismatch")
				}
				if real.Meta.Bays != nil && copy.Bays != nil && *real.Meta.Bays != *copy.Bays {
					issues = append(issues, name+": bay mismatch")
				}
			}
		}
		out = append(out, map[string]any{"instance": node.ID, "issues": issues})
	}
	WriteResponse(w, out)
}

// PlatformsRebuildHandler destroys every planet's copies and asks the normal mirror to
// recreate them from the space server.
func PlatformsRebuildHandler(w http.ResponseWriter, r *http.Request) {
	space, known := spaceInstance()
	if !known {
		fail(w, http.StatusConflict, "no space server in the fleet")
		return
	}
	failed := map[string]string{}
	for _, node := range registry.Hosted() {
		// A planet holds copies; a custom or editor instance has none to rebuild, and the
		// mirror would refuse it as "not a planet" anyway.
		if node.ID == space.ID || node.Kind != "planet" {
			continue
		}
		if _, err := callMod(node, "rebuild_platforms", map[string]any{}); err != nil {
			failed[node.ID] = err.Error()
		}
	}
	time.Sleep(3 * time.Second)
	go pushPlatforms()
	WriteResponse(w, map[string]any{"queued": true, "failed": failed})
}

// PlatformsCreateHandler creates a real platform on the space server from any planet's
// request. The user does not need to be on the launch planet: the space server is the
// authority, and the launch planet only gets the normal mirror copy.
func PlatformsCreateHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string `json:"name"`
		Planet string `json:"planet"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "bad create request: %v", err)
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		fail(w, http.StatusBadRequest, "a platform needs a name")
		return
	}
	if strings.TrimSpace(body.Planet) == "" {
		body.Planet = "nauvis"
	}
	if _, known := spaceInstance(); !known {
		fail(w, http.StatusConflict, "no space server in the fleet")
		return
	}
	createFleetPlatform("manager", body.Name, body.Planet)
	WriteResponse(w, map[string]any{"name": body.Name, "planet": body.Planet, "status": "requested"})
}

func PlatformsPage(w http.ResponseWriter, r *http.Request) {
	platformState.mu.RLock()
	views := platformState.view()
	platformState.mu.RUnlock()

	initial := make([]platformView, 0, 1)
	for _, view := range views {
		if view.Instance == "space" {
			initial = append(initial, view)
			break
		}
	}
	raw, _ := json.Marshal(initial)
	encoded := strings.ReplaceAll(string(raw), "<", `\u003c`)
	encoded = strings.ReplaceAll(encoded, ">", `\u003e`)
	encoded = strings.ReplaceAll(encoded, "&", `\u0026`)

	w.Header().Set("Content-Type", "text/html;charset=UTF-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(fleetPage("Platforms", "platforms", strings.Replace(platformsContent, "__INITIAL__", encoded, 1))))
}

const platformsContent = `<style>
.fac-grid-wrap{overflow-x:auto;padding-bottom:2px}
.fac-grid{display:grid;grid-template-columns:repeat(10,40px);gap:2px;width:max-content}
.fac-slot{position:relative;width:40px;height:40px;background:#1C1C1C;box-shadow:inset 0 0 0 2px rgba(0,0,0,.65),inset 0 0 0 3px rgba(255,255,255,.06);display:flex;align-items:center;justify-content:center}
.fac-slot.empty{background:#2B2A2A;opacity:.55}
.fac-slot:hover{box-shadow:inset 0 0 0 2px #E39827}
.fac-slot img{width:32px;height:32px;image-rendering:pixelated;pointer-events:none}
.fac-fallback{display:none;font:700 10px/1 system-ui,sans-serif;color:#8E8E8E;letter-spacing:.02em}
.fac-count{position:absolute;right:2px;bottom:1px;font:700 11px/1 system-ui,sans-serif;color:#F9F9F9;text-shadow:0 1px 2px #000,0 0 3px #000;pointer-events:none}
.fac-quality{position:absolute;left:2px;top:1px;font:700 9px/1 system-ui,sans-serif;text-shadow:0 1px 2px #000;pointer-events:none}
.fac-drift-positive .fac-count{color:#92e897}
.fac-drift-negative .fac-count{color:#FF9B9B}
.quality-uncommon{border-color:#5EB663}.quality-rare{border-color:#5C8FFF}.quality-epic{border-color:#B76BFF}.quality-legendary{border-color:#E39827}
</style>
<div class="accentuated rounded-sm bg-gray-dark shadow-xl pb-4 mb-6">
  <div class="px-4 py-2 text-xl text-dirty-white font-bold">Platform logistics</div>
  <div class="text-white rounded-sm bg-gray-medium shadow-inner mx-4 px-6 pt-4 pb-6">
    <p class="mb-4 text-sm text-gray-light">The space server is authoritative. Select an instance to see its mirrored cargo and requests. Drift is shown only while both snapshots are live.</p>
    <div class="flex flex-wrap gap-3 mb-4">
      <button id="resync" class="bg-gray-light hover:glow-orange hover:bg-orange py-2 px-4 inline-block accentuated text-black font-bold">Resync copies from space</button>
      <button id="check" class="bg-gray-light hover:glow-orange hover:bg-orange py-2 px-4 inline-block accentuated text-black font-bold">Check copies</button>
      <button id="rebuild" class="bg-red hover:glow-red hover:bg-red-light py-2 px-4 inline-block accentuated text-black font-bold">Force rebuild copies</button>
    </div>
    <div class="flex flex-wrap gap-3 mb-4">
      <input id="new_name" placeholder="New platform name" class="shadow appearance-none border py-2 px-3 text-black w-48">
      <select id="new_planet" class="shadow appearance-none border py-2 px-3 text-black w-48">
        <option value="nauvis">nauvis</option>
        <option value="vulcanus">vulcanus</option>
        <option value="fulgora">fulgora</option>
        <option value="gleba">gleba</option>
        <option value="aquilo">aquilo</option>
      </select>
      <button id="create" class="bg-green hover:glow-green hover:bg-green-light py-2 px-4 inline-block accentuated text-black font-bold">Create platform</button>
    </div>
    <div id="instances" class="flex flex-wrap gap-2 mb-4"></div>
    <pre id="out" class="bg-black text-gray-light p-3 text-sm overflow-x-auto mt-4 hidden"></pre>
    <div id="app"></div>
  </div>
</div>
<script>
const INITIAL = __INITIAL__;
const fmt = n => (n === null || n === undefined) ? '—' : Number(n).toLocaleString();
const escapeHTML = s => String(s).replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const iconVersion = '2';
const iconURL = item => '/api/fleet/platforms/icon?item='+encodeURIComponent(item)+'&v='+iconVersion;
const qualityClass = quality => quality && quality !== 'normal' ? ' quality-'+encodeURIComponent(quality) : '';
const qualityTag = quality => quality && quality !== 'normal' ? '<span class="fac-quality quality-'+escapeHTML(quality)+'">'+escapeHTML(quality.slice(0,3).toUpperCase())+'</span>' : '';

function iconFailed(img) {
  img.style.display = 'none';
  const fallback = img.nextElementSibling;
  if (fallback) fallback.style.display = 'block';
}

function slot(item, signed) {
  const count = Number(item.count) || 0;
  const label = escapeHTML(item.item) + (item.quality && item.quality !== 'normal' ? ' ['+escapeHTML(item.quality)+']' : '') + ' × ' + fmt(count);
  const sign = signed && count !== 0 ? (count > 0 ? 'fac-drift-positive' : 'fac-drift-negative') : '';
  const shown = signed ? (count > 0 ? '+' : '') + fmt(count) : fmt(count);
  return '<div class="fac-slot'+qualityClass(item.quality)+' '+sign+'" title="'+label+'">'
    + '<img src="'+iconURL(item.item)+'" alt="" loading="lazy" onerror="iconFailed(this)">'
    + '<span class="fac-fallback">'+escapeHTML(String(item.item||'?').slice(0,3).toUpperCase())+'</span>'
    + qualityTag(item.quality)
    + '<span class="fac-count">'+shown+'</span></div>';
}

function grid(items, minimum, signed) {
  const list = items || [];
  const total = Math.max(minimum, Math.ceil(list.length/10)*10);
  let out = '';
  for (let i=0; i<total; i++) out += i < list.length ? slot(list[i], signed) : '<div class="fac-slot empty" aria-hidden="true"></div>';
  return '<div class="fac-grid-wrap"><div class="fac-grid">'+out+'</div></div>';
}

let nodes = [];
let sync = {};
let selected = 'space';
let views = Array.isArray(INITIAL) ? INITIAL.slice() : [];

function nodeFor(id) { return nodes.find(n => n.id === id); }
function viewFor(id) { return views.find(v => v.instance === id); }
function statusFor(id) {
  const node = nodeFor(id);
  if (!node) return {label:'unknown', cls:'text-gray-light'};
  if (!node.running) return {label:'offline', cls:'text-gray-light'};
  const state = sync[id];
  if (!state || state.stale) return {label:'stale', cls:'text-orange'};
  return {label:'live', cls:'text-green'};
}
function updatedText(view) {
  if (!view || !view.updated || String(view.updated).startsWith('0001-')) return 'never';
  return new Date(view.updated).toLocaleString();
}
function renderTabs() {
  const tabs = document.getElementById('instances');
  const order = ['space'].concat(nodes.map(n => n.id).filter(id => id !== 'space'));
  tabs.innerHTML = order.map(id => {
    const state = statusFor(id);
    const active = id === selected;
    return '<button data-instance="'+escapeHTML(id)+'" class="'+(active?'bg-orange':'bg-gray-light hover:bg-orange')+' hover:glow-orange py-1 px-2 accentuated text-black font-bold">'+escapeHTML(id)+' <span class="'+state.cls+'">'+state.label+'</span></button>';
  }).join('');
}
function driftCard(view) {
  if (!view || !view.audit_diff) return '';
  const entries = Object.entries(view.audit_diff).map(([key, count]) => {
    const parts = key.split('|');
    return {item: parts[0], quality: parts[1] || 'normal', count: count};
  });
  if (!entries.length) return '';
  entries.sort((a,b) => Math.abs(b.count) - Math.abs(a.count));
  return '<div class="accentuated rounded-sm bg-gray-dark shadow-xl pb-4 mb-4"><div class="px-4 py-2 text-xl text-dirty-white font-bold">Drift vs space</div><div class="text-white rounded-sm bg-gray-medium shadow-inner mx-4 px-4 pt-3 pb-4"><p class="text-sm text-gray-light mb-2">Green: this copy needs more. Red: this copy has excess.</p>'+grid(entries, 10, true)+'</div></div>';
}
function render() {
  const app = document.getElementById('app');
  const node = nodeFor(selected);
  const state = statusFor(selected);
  const view = viewFor(selected);
  if (!view) {
    app.innerHTML = '<p class="text-gray-light">'+(node && !node.running ? 'This server is offline; no snapshot is stored for it yet.' : 'No platform data has arrived from this server yet.')+'</p>';
    return;
  }
  const platforms = view.platforms || [];
  let html = '<div class="text-sm text-gray-light mb-3">Last update: '+escapeHTML(updatedText(view))+' · <span class="'+state.cls+'">'+state.label+'</span> · '+platforms.length+' platforms</div>';
  if (view.stale || state.label !== 'live') html += '<p class="text-sm text-orange mb-3">Showing the last stored snapshot. Drift is hidden until this server and space are both live.</p>';
  html += driftCard((view.stale || state.label !== 'live') ? null : view);
  if (!platforms.length) {
    html += '<p class="text-gray-light">No platforms are mirrored on this server.</p>';
  } else {
    html += platforms.map(p => {
      const where = p.location || p.connection || 'in transit';
      const distance = p.distance ? ' · distance '+Number(p.distance).toFixed(1) : '';
      const paused = p.paused ? ' · paused' : '';
      return '<div class="accentuated rounded-sm bg-gray-dark shadow-xl pb-4 mb-4">'
        + '<div class="px-4 py-2 flex flex-wrap items-baseline gap-3"><span class="text-xl text-dirty-white font-bold">'+escapeHTML(p.name||'unnamed')+'</span><span class="text-sm text-gray-light">'+escapeHTML(where)+distance+paused+'</span></div>'
        + '<div class="text-white rounded-sm bg-gray-medium shadow-inner mx-4 px-4 pt-3 pb-4"><div class="grid grid-cols-1 xl:grid-cols-2 gap-4">'
        + '<div><div class="font-bold text-dirty-white mb-2">Cargo</div>'+grid(p.cargo, 20, false)+'</div>'
        + '<div><div class="font-bold text-dirty-white mb-2">Requests</div>'+grid(p.requests, 10, false)+'</div>'
        + '</div></div></div>';
    }).join('');
  }
  app.innerHTML = html;
}
async function loadMeta() {
  try {
    const [nodeResponse, syncResponse] = await Promise.all([
      fetch('/api/nodes', {credentials:'same-origin'}),
      fetch('/api/fleet/platforms/sync-status', {credentials:'same-origin'})
    ]);
    if (nodeResponse.ok) nodes = await nodeResponse.json();
    if (syncResponse.ok) sync = await syncResponse.json();
    renderTabs();
    render();
  } catch (e) { console.error(e); }
}
async function loadSelected() {
  try {
    const response = await fetch('/api/fleet/platforms/detail?instance='+encodeURIComponent(selected), {credentials:'same-origin'});
    if (response.status === 401) { document.getElementById('app').textContent = 'Log in to the manager first.'; return; }
    if (!response.ok) throw new Error('HTTP '+response.status);
    const found = await response.json();
    views = views.filter(v => v.instance !== selected).concat(found);
    renderTabs();
    render();
  } catch (e) {
    document.getElementById('app').textContent = 'Could not read the platform store: '+e;
  }
}
function say(text) {
  const out = document.getElementById('out');
  out.classList.remove('hidden');
  out.textContent = text;
}
document.getElementById('instances').onclick = event => {
  const button = event.target.closest('button[data-instance]');
  if (!button || button.dataset.instance === selected) return;
  selected = button.dataset.instance;
  renderTabs();
  render();
  loadSelected();
};
document.getElementById('resync').onclick = async () => {
  const button = document.getElementById('resync');
  button.disabled = true; say('Pulling dumps and applying differences…');
  try {
    const response = await fetch('/api/fleet/platforms/resync', {method:'POST', credentials:'same-origin'});
    say(JSON.stringify(await response.json(), null, 2));
    await loadSelected();
  } catch (e) { say(String(e)); }
  button.disabled = false;
};
document.getElementById('check').onclick = async () => {
  const button = document.getElementById('check');
  button.disabled = true; say('Checking live platform contents…');
  try {
    const response = await fetch('/api/fleet/platforms/check', {credentials:'same-origin'});
    say(JSON.stringify(await response.json(), null, 2));
  } catch (e) { say(String(e)); }
  button.disabled = false;
};
document.getElementById('rebuild').onclick = async () => {
  const button = document.getElementById('rebuild');
  button.disabled = true; say('Destroying and recreating copies…');
  try {
    const response = await fetch('/api/fleet/platforms/rebuild', {method:'POST', credentials:'same-origin'});
    say(JSON.stringify(await response.json(), null, 2));
    await loadSelected();
  } catch (e) { say(String(e)); }
  button.disabled = false;
};
document.getElementById('create').onclick = async () => {
  const name = document.getElementById('new_name').value.trim();
  const planet = document.getElementById('new_planet').value;
  if (!name) { say('Enter a platform name.'); return; }
  const button = document.getElementById('create');
  button.disabled = true;
  try {
    const response = await fetch('/api/fleet/platforms/create', {
      method: 'POST', credentials: 'same-origin',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({name, planet})
    });
    say(response.ok ? 'Requested '+name+' at '+planet+'.' : await response.text());
    await loadSelected();
  } catch (e) { say(String(e)); }
  button.disabled = false;
};
render();
loadMeta();
loadSelected();
setInterval(() => { loadMeta(); loadSelected(); }, 5000);
</script>`

// callMod invokes one of the mod's calls through the node and returns the JSON the mod
// printed. The node wraps it as {"output":"..."} because RCON is text.
func callMod(node nodes.Node, fn string, args ...any) (json.RawMessage, error) {
	var envelope struct {
		Output string `json:"output"`
	}
	if err := registry.Post(node, "/call", map[string]any{"fn": fn, "args": args}, &envelope, nodes.WriteTimeout); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(envelope.Output)
	if raw == "" {
		return nil, fmt.Errorf("%s returned nothing for %s", node.ID, fn)
	}
	return json.RawMessage(raw), nil
}

// pullInstance asks one server for its current picture: the cheap metadata first, then
// every hub in pages. This is the resync's read; the scheduled pushes are the same data.
func pullInstance(node nodes.Node, reason string) error {
	log.Printf("[%s]: called fleet resync. Reason: %s", node.ID, reason)

	// The metadata is paged over RCON: a fleet with long platform names does not fit in
	// one frame. The hub pages use 20 stacks for the same reason; the UDP push can carry
	// more because a datagram is 64 KB.
	platforms := []platformMeta{}
	offset := 0
	for pages := 0; pages < 100; pages++ {
		raw, err := callMod(node, "platform_meta_page", map[string]any{
			"offset": offset, "limit": 4,
		})
		if err != nil {
			return err
		}
		var page struct {
			Platforms platformMetaList `json:"platforms"`
			Total     int              `json:"total"`
			Next      int              `json:"next"`
			Done      bool             `json:"done"`
		}
		// The node's RCON answer can carry more than one JSON value. Decode the first
		// value instead of requiring the whole string to be one object.
		if err := json.NewDecoder(strings.NewReader(string(raw))).Decode(&page); err != nil {
			return err
		}
		platforms = append(platforms, page.Platforms...)

		platformState.mu.Lock()
		platformState.ingestMeta(node.ID, []platformMeta(page.Platforms))
		platformState.mu.Unlock()

		if page.Done || page.Next <= offset {
			break
		}
		offset = page.Next
	}

	for _, entry := range platforms {
		cursor := 0
		for pages := 0; pages < 2000; pages++ {
			pageRaw, err := callMod(node, "platform_hub_dump", map[string]any{
				"index": entry.Index, "cursor": cursor, "limit": 20,
			})
			if err != nil {
				return err
			}

			var dump platformDump
			if err := json.NewDecoder(strings.NewReader(string(pageRaw))).Decode(&dump); err != nil {
				return err
			}
			if !dump.OK && dump.Error != "" {
				return fmt.Errorf("%s: %s", node.ID, dump.Error)
			}
			if dump.Instance == "" {
				dump.Instance = node.ID
			}
			if dump.Platform.Index == 0 {
				dump.Platform.Index = entry.Index
				dump.Platform.Name = entry.Name
			}

			platformState.mu.Lock()
			platformState.ingestDump(dump)
			platformState.mu.Unlock()

			if dump.Done {
				break
			}
			if dump.Next <= cursor {
				break
			}
			cursor = dump.Next
		}
	}

	return nil
}

// spaceInstance names the server the real platforms live on.
func spaceInstance() (nodes.Node, bool) {
	// The UDP listener starts before the registry is built. A nil registry here panicked
	// the cargo sweep on its first tick, killing the round-robin goroutine; only platforms
	// whose cargo changed (the hub-dump trigger) ever synced after that.
	if registry == nil {
		return nodes.Node{}, false
	}
	if node, known := registry.Get("space"); known {
		return node, true
	}
	for _, node := range registry.List() {
		if node.Kind == "space" {
			return node, true
		}
	}
	return nodes.Node{}, false
}

func itemKey(item platformItem) string {
	return item.Item + "|" + item.Quality
}

// diffItems returns what the copy must gain or lose to match the space hub: positive
// counts are inserted, negative counts removed.
func diffItems(space, copy []platformItem) []platformItem {
	sum := func(items []platformItem) map[string]int64 {
		out := map[string]int64{}
		for _, item := range items {
			out[itemKey(item)] += item.Count
		}
		return out
	}

	wanted := sum(space)
	have := sum(copy)

	keys := map[string]bool{}
	for key := range wanted {
		keys[key] = true
	}
	for key := range have {
		keys[key] = true
	}

	out := []platformItem{}
	for key := range keys {
		delta := wanted[key] - have[key]
		if delta == 0 {
			continue
		}
		parts := strings.SplitN(key, "|", 2)
		item := platformItem{Item: parts[0], Quality: "normal", Count: delta}
		if len(parts) == 2 && parts[1] != "" {
			item.Quality = parts[1]
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Item != out[j].Item {
			return out[i].Item < out[j].Item
		}
		return out[i].Quality < out[j].Quality
	})
	return out
}

func auditDifference(totals, space map[string]int64) map[string]int64 {
	diff := map[string]int64{}
	for key, count := range totals {
		if delta := count - space[key]; delta != 0 {
			diff[key] = delta
		}
	}
	for key, count := range space {
		if _, seen := totals[key]; !seen && count != 0 {
			diff[key] = -count
		}
	}
	return diff
}

func sameRequests(a, b []platformRequest) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index].Item != b[index].Item || a[index].Quality != b[index].Quality ||
			a[index].Count != b[index].Count || a[index].MaxCount != b[index].MaxCount {
			return false
		}
	}
	return true
}

// PlatformsResyncHandler triggers the one resync path. The reason is carried into the log,
// because "a resync ran" is not enough when the repair was automatic.
func PlatformsResyncHandler(w http.ResponseWriter, r *http.Request) {
	reason := strings.TrimSpace(r.URL.Query().Get("reason"))
	if reason == "" {
		reason = "manual request"
	}

	result, err := resyncFleet(reason)
	if err != nil {
		fail(w, http.StatusBadGateway, "%s", err)
		return
	}
	WriteResponse(w, result)
}

// resyncFleet pulls a fresh picture from the space server and every planet, computes the
// differences, and sends each planet only what it is missing or over. It never writes to
// the space server: the real platforms are the source. A manual endpoint and the
// audit-driven repair share this, so a UDP mismatch is fixed by the same code.
func resyncFleet(reason string) (map[string]any, error) {
	// Retired. The fleet-wide picture is replaced by reconcileConnectors, which reads and
	// applies one planet at a time and verifies the two hub weights.
	return nil, fmt.Errorf("the fleet-wide platform resync is retired; use the connector reconcile")
	if registry == nil {
		return nil, fmt.Errorf("no fleet registry")
	}

	resyncRunMu.Lock()
	defer resyncRunMu.Unlock()

	space, known := spaceInstance()
	if !known {
		return nil, fmt.Errorf("the fleet has no space server")
	}

	pulled := map[string]string{}
	for _, node := range registry.Hosted() {
		if err := pullInstance(node, reason); err != nil {
			pulled[node.ID] = err.Error()
			log.Printf("[%s]: fleet resync could not read it: %v", node.ID, err)
			continue
		}
		pulled[node.ID] = "ok"
	}

	type platformDiff struct {
		Platform string         `json:"platform"`
		Cargo    []platformItem `json:"cargo,omitempty"`
		Requests bool           `json:"requests,omitempty"`
	}
	type instanceResult struct {
		Pulled  string         `json:"pulled"`
		Diffs   []platformDiff `json:"diffs,omitempty"`
		Applied []string       `json:"applied,omitempty"`
		Error   string         `json:"error,omitempty"`
	}

	// Take a copy of the two sides under the lock, then do the RCON calls without it: a
	// dump arriving while a resync is applying must not wait on the network.
	type pair struct {
		name    string
		ordinal int
		space   platformCopy
		copy    platformCopy
	}
	type instancePairs struct {
		node    nodes.Node
		pairs   []pair
		missing bool
	}
	work := []instancePairs{}

	// Platforms are paired by name and order, not by index: a copy carries the real name
	// but the game assigns it its own index, and names are not unique. Within one name,
	// sorting by index gives the same order on both servers, and that order is what the
	// mod's own copy builder uses.
	group := func(copies map[string]*platformCopy) map[string][]platformCopy {
		out := map[string][]platformCopy{}
		for _, copy := range copies {
			out[copy.Meta.Name] = append(out[copy.Meta.Name], *copy)
		}
		for name := range out {
			group := out[name]
			sort.Slice(group, func(i, j int) bool { return group[i].Meta.Index < group[j].Meta.Index })
			out[name] = group
		}
		return out
	}

	platformState.mu.RLock()
	spaceGroups := group(platformState.instances[space.ID])
	for _, node := range registry.Hosted() {
		if node.ID == space.ID {
			continue
		}
		entry := instancePairs{node: node}
		copyGroups := group(platformState.instances[node.ID])
		for name, reals := range spaceGroups {
			copies := copyGroups[name]
			for index := range reals {
				if index >= len(copies) {
					entry.missing = true
					continue
				}
				entry.pairs = append(entry.pairs, pair{
					name: name, ordinal: index + 1, space: reals[index], copy: copies[index],
				})
			}
		}
		work = append(work, entry)
	}
	platformState.mu.RUnlock()

	results := map[string]instanceResult{}
	for _, entry := range work {
		result := instanceResult{Pulled: pulled[entry.node.ID]}
		if entry.missing {
			result.Error = "a copy has no platform with one of the real names"
		}

		for _, pair := range entry.pairs {
			ops := diffItems(pair.space.Cargo, pair.copy.Cargo)
			requests := !sameRequests(pair.space.Requests, pair.copy.Requests)
			if len(ops) == 0 && !requests {
				continue
			}

			result.Diffs = append(result.Diffs, platformDiff{
				Platform: pair.name, Cargo: ops, Requests: requests,
			})

			if len(ops) > 0 {
				payload := map[string]any{
					"platform": pair.name, "ordinal": pair.ordinal, "ops": ops,
				}
				if pair.space.Meta.Bays != nil {
					payload["bays"] = *pair.space.Meta.Bays
				}
				answer, err := callMod(entry.node, "apply_cargo_delta", payload)
				if err != nil {
					result.Error = err.Error()
					continue
				}
				result.Applied = append(result.Applied, fmt.Sprintf("%s cargo: %s", pair.name, strings.TrimSpace(string(answer))))
			}

			if requests {
				payload := map[string]any{
					"platform": pair.name, "ordinal": pair.ordinal, "requests": pair.space.Requests,
				}
				if pair.space.Meta.Bays != nil {
					payload["bays"] = *pair.space.Meta.Bays
				}
				answer, err := callMod(entry.node, "apply_requests", payload)
				if err != nil {
					result.Error = err.Error()
					continue
				}
				result.Applied = append(result.Applied, fmt.Sprintf("%s requests: %s", pair.name, strings.TrimSpace(string(answer))))
			}
		}
		results[entry.node.ID] = result
	}

	return map[string]any{"space": space.ID, "pulled": pulled, "instances": results}, nil
}

var (
	resyncRunMu  sync.Mutex
	autoResyncMu sync.Mutex
	autoResyncAt time.Time

	podMu   sync.Mutex
	podDone = map[string]time.Time{}
)

// spacePlatformFor finds the real platform by name and the same index order the copy builder
// uses. The copy's ordinal is its position among platforms of that name.
func spacePlatformFor(name string, ordinal int) *platformCopy {
	platformState.mu.RLock()
	defer platformState.mu.RUnlock()
	space, known := spaceInstance()
	if !known {
		return nil
	}
	var group []*platformCopy
	for _, copy := range platformState.instances[space.ID] {
		if copy.Meta.Name == name {
			group = append(group, copy)
		}
	}
	sort.Slice(group, func(i, j int) bool { return group[i].Meta.Index < group[j].Meta.Index })
	if ordinal < 1 || ordinal > len(group) {
		return nil
	}
	return group[ordinal-1]
}

// handlePlatformPod applies one planet-side cargo move to the real hub on the space server.
// It is a delta: add for a delivery to a copy, remove for a launch from a copy. The event id
// makes the mod's re-sends harmless.
func handlePlatformPod(raw []byte, source string) {
	var event struct {
		ID        string `json:"id"`
		Instance  string `json:"instance"`
		Direction string `json:"direction"`
		Platform  struct {
			Name    string `json:"name"`
			Ordinal int    `json:"ordinal"`
		} `json:"platform"`
		Cargo []platformItem `json:"cargo"`
	}
	if err := json.Unmarshal(raw, &event); err != nil {
		return
	}
	if event.ID == "" || event.Platform.Name == "" || len(event.Cargo) == 0 {
		return
	}
	if event.Direction != "add" && event.Direction != "remove" {
		return
	}

	podMu.Lock()
	if _, seen := podDone[event.ID]; seen {
		podMu.Unlock()
		return
	}
	now := time.Now().UTC()
	podDone[event.ID] = now
	for id, at := range podDone {
		if now.Sub(at) > time.Hour {
			delete(podDone, id)
		}
	}
	podMu.Unlock()

	space, known := spaceInstance()
	if !known {
		podMu.Lock()
		delete(podDone, event.ID)
		podMu.Unlock()
		return
	}

	real := spacePlatformFor(event.Platform.Name, event.Platform.Ordinal)
	sign := int64(1)
	if event.Direction == "remove" {
		sign = -1
	}
	ops := make([]map[string]any, 0, len(event.Cargo))
	for _, item := range event.Cargo {
		if item.Count > 0 {
			ops = append(ops, map[string]any{
				"item": item.Item, "quality": item.Quality, "count": sign * item.Count,
			})
		}
	}
	if len(ops) == 0 {
		return
	}
	payload := map[string]any{
		"platform": event.Platform.Name,
		"ordinal":  event.Platform.Ordinal,
		"ops":      ops,
	}
	if real != nil && real.Meta.Bays != nil {
		payload["bays"] = *real.Meta.Bays
	}
	answer, err := callMod(space, "apply_cargo_delta", payload)
	if err != nil {
		podMu.Lock()
		delete(podDone, event.ID)
		podMu.Unlock()
		log.Printf("platform_pod: %s %s %s failed: %v", source, event.Direction, event.Platform.Name, err)
		return
	}
	log.Printf("platform_pod: %s %s %s ordinal %d: %s", source, event.Direction,
		event.Platform.Name, event.Platform.Ordinal, strings.TrimSpace(string(answer)))
}

// requestAutoResync repairs a copy after the aggregate audit found a mismatch. The audit
// runs once a minute; the cooldown keeps a persistent mismatch (say, a busy server refusing
// requests) from turning that into a resync storm.
func requestAutoResync(instance string) {
	if registry == nil {
		return
	}

	autoResyncMu.Lock()
	if time.Since(autoResyncAt) < 45*time.Second {
		autoResyncMu.Unlock()
		return
	}
	autoResyncAt = time.Now()
	autoResyncMu.Unlock()

	go func() {
		if _, err := resyncFleet("manager data mismatch"); err != nil {
			log.Printf("[%s]: fleet resync failed: %v", instance, err)
		}
	}()
}

// ---- persistence -------------------------------------------------------------

type storedPlatforms struct {
	Instances map[string]map[string]*platformCopy `json:"instances"`
	Audits    map[string]map[string]int64         `json:"audits"`
	AuditDiff map[string]map[string]int64         `json:"audit_diff"`
	AuditAt   map[string]time.Time                `json:"audit_at"`
	Updated   map[string]time.Time                `json:"updated"`
}
