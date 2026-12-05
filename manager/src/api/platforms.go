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
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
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

// markUpdated records an actual platform/connector event for the freshness endpoint. The
// old platform_meta stream is retired; connector_state and connector_pod are the live
// platform traffic now, so they are what makes an instance fresh.
func (s *platformStore) markUpdated(instance string) {
	if instance == "" {
		return
	}
	s.mu.Lock()
	s.updated[instance] = time.Now().UTC()
	s.dirty = true
	s.mu.Unlock()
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
	if instance != "" && (strings.HasPrefix(head.Kind, "connector_") || strings.HasPrefix(head.Kind, "platform_")) {
		platformState.markUpdated(instance)
	}

	switch head.Kind {
	case "connector_state", "connector_pod", "connector_deleted", "connector_bay", "connector_ready", "sync_probe":
		// The connector mirror: one platform per planet, both sides writable, applied to
		// the counterpart and verified by the hub weight.
		handleConnectorUDP(head.Kind, raw)

	case "research", "research_event", "research_level":
		// Research levels belong to the ledger, exactly like cargo: a push from one planet
		// is applied to the fleet's canonical value and the planets behind it are raised to
		// it. Handled next to the connector because the ledger is the writer for both.
		handleConnectorUDP(head.Kind, raw)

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
			safego.Go("platform requests", func() {
				applyRequestsToCopies(instance, payload.Name, payload.Index, payload.Requests, payload.Bays)
				// The copy write is only half the contract. Recalculate the connector
				// groups from the real sources so every planet receives the edit even when
				// the mod's own demand write was missed.
				queueRequestRecalc("platform request edit")
			})
		} else {
			requestAutoResync(instance)
		}

	case "platform_create":
		// A planet removed a native platform it should not own. The space server is where
		// real platforms live: build it there under the same name at the same planet, then
		// ack the origin so the mod stops resending. Ignored from the space server itself.
		var payload struct {
			Instance    string `json:"instance"`
			Name        string `json:"name"`
			Location    string `json:"location"`
			StarterPack string `json:"starter_pack"`
			Quality     string `json:"quality"`
			RequestID   string `json:"request_id"`
			Tries       int    `json:"tries"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil || payload.Name == "" {
			return
		}
		if instance == "space" {
			return
		}
		queuePlatformCreate(platformCreate{
			Instance:    instance,
			Name:        payload.Name,
			Location:    payload.Location,
			StarterPack: payload.StarterPack,
			Quality:     payload.Quality,
			RequestID:   payload.RequestID,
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

	// Request resync is deliberately request-only: recalculate the real sources and write
	// incoming/outgoing. The full connector sweep also copies cargo and can take minutes on
	// a busy hub, which is not what a request edit needs.
	syncRequestGroups(reason)
	WriteResponse(w, map[string]any{"synced": true, "reason": reason})
}

var (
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
		log.Printf("[%s]: platform data mismatch; recalculating requests from sources", instance)
		syncRequestGroups("platform data mismatch")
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
