package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// Connector platforms: one per planet, present in the planet save and the space save.
//
// Both sides are writable. The mod pushes the whole connector state after any edit; the
// manager applies the same state to the counterpart and compares the hub weight. A weight
// that does not match is the one thing a lost datagram or a half-applied write looks like,
// so it triggers a targeted resync of that single connector.
//
// Ordering is a Lamport clock carried by the mod. A higher clock is a later edit; an equal
// clock is a conflict, and the planet side wins by rule. That is the whole conflict policy.

// connectorState is the mod's connector_state payload. Every field is optional because the
// same shape carries a request edit, a bay build, a cargo delta and a boot snapshot.
type connectorState struct {
	Planet   string           `json:"planet"`
	Role     string           `json:"role"`
	Name     string           `json:"name"`
	Exists   bool             `json:"exists"`
	Hub      bool             `json:"hub"`
	Clock    uint64           `json:"clock"`
	BaySeq   uint64           `json:"bay_seq"`
	Weight   *float64         `json:"weight"`
	Cargo    platformItemList `json:"cargo"`
	HasCargo bool             `json:"has_cargo"`
	// HasRequests separates "the lists are empty" from "this message does not carry them".
	// Without it a cleared request is never written to the counterpart.
	HasRequests bool                `json:"has_requests"`
	Bays        *int                `json:"bays"`
	Layout      string              `json:"layout"`
	Incoming    platformRequestList `json:"incoming"`
	Outgoing    platformRequestList `json:"outgoing"`
	Buffer      platformRequestList `json:"buffer"`
	Pad         platformRequestList `json:"pad"`
	Reason      string              `json:"reason"`
}

type connectorRecord struct {
	Planet  string
	Clock   uint64
	Role    string
	State   connectorState
	Updated time.Time
}

// connectorApplyReply is what the mod returns for a state apply or a pod delta. The
// shortfalls are the audit trail: a remove that moved less than it wanted is the signature
// of the same item being consumed on both sides before the mirror caught up.
type connectorApplyReply struct {
	OK         bool                 `json:"ok"`
	Applied    int                  `json:"applied"`
	Weight     *float64             `json:"weight"`
	Clock      uint64               `json:"clock"`
	Error      string               `json:"error"`
	GroupsOK   *bool                `json:"groups_ok"`
	PadOK      *bool                `json:"pad_ok"`
	Shortfalls []connectorShortfall `json:"shortfalls"`
}

type connectorShortfall struct {
	Item      string `json:"item"`
	Quality   string `json:"quality"`
	Operation string `json:"operation"`
	Wanted    int64  `json:"wanted"`
	Moved     int64  `json:"moved"`
}

func logConnectorReply(reply connectorApplyReply, planet, target string) {
	for _, short := range reply.Shortfalls {
		log.Printf("connector: %s %s cargo shortfall: %s %s/%s wanted %d moved %d",
			planet, target, short.Operation, short.Item, short.Quality, short.Wanted, short.Moved)
	}
	if reply.GroupsOK != nil && !*reply.GroupsOK {
		log.Printf("connector: %s %s request groups were not written", planet, target)
	}
	if reply.PadOK != nil && !*reply.PadOK {
		log.Printf("connector: %s %s pad requests were not written", planet, target)
	}
}

var (
	connectorMu     sync.Mutex
	connectorStates = map[string]*connectorRecord{}

	connectorApplyMu  sync.Mutex
	connectorApplyAt  = map[string]time.Time{}
	connectorDeleteAt = map[string]time.Time{}

	connectorPodMu   sync.Mutex
	connectorPodDone = map[string]time.Time{}

	connectorBayMu    sync.Mutex
	connectorBayClock = map[string]uint64{}

	connectorBaySeqMu sync.Mutex
	connectorBaySeq   = map[string]uint64{}

	connectorLocks sync.Map // planet -> *sync.Mutex
)

func connectorLock(planet string) *sync.Mutex {
	value, _ := connectorLocks.LoadOrStore(planet, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// The startup pre-sync barrier.
//
// Every server sends connector_ready from its first tick. The fleet start/load marks the
// expected instances before starting them; the manager waits for that set, then pauses the
// fleet and runs the one sweep. Boot connector_state pushes are recorded but not applied
// while the barrier is up, so a half-loaded side cannot write over its counterpart before
// the planet's hub has been read.
type connectorStartupState struct {
	mu         sync.Mutex
	active     bool
	expected   map[string]bool
	ready      map[string]bool
	blocked    map[string]bool
	seen       map[string]bool
	queue      []connectorState
	firstReady time.Time
	wake       chan struct{}
}

var connectorStartup = &connectorStartupState{
	expected: map[string]bool{},
	ready:    map[string]bool{},
	blocked:  map[string]bool{},
	seen:     map[string]bool{},
}

func beginConnectorStartup(list []nodes.Node) {
	s := connectorStartup
	s.mu.Lock()
	s.active = true
	s.expected = map[string]bool{}
	s.ready = map[string]bool{}
	s.blocked = map[string]bool{}
	s.seen = map[string]bool{}
	s.queue = nil
	s.firstReady = time.Time{}
	s.wake = make(chan struct{}, 1)
	for _, node := range list {
		s.expected[node.ID] = true
	}
	total := len(s.expected)
	s.mu.Unlock()
	log.Printf("connector: startup pre-sync waiting for %d instance(s)", total)
}

func connectorStartupActive() bool {
	s := connectorStartup
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *connectorStartupState) allReadyLocked() bool {
	for id := range s.expected {
		if s.blocked[id] {
			continue
		}
		if !s.ready[id] {
			return false
		}
	}
	return true
}

func handleConnectorReady(instance, role, version string, protocol int, epoch string) {
	if instance == "" {
		return
	}
	s := connectorStartup
	s.mu.Lock()

	// A ready event can arrive before any FleetStart has called beginConnectorStartup.
	// These maps are then still the global defaults; a nil map here used to panic while
	// the mutex was held, which left every later stop waiting on it forever.
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if s.blocked == nil {
		s.blocked = map[string]bool{}
	}
	if s.ready == nil {
		s.ready = map[string]bool{}
	}

	if s.seen[instance+"|"+epoch] {
		s.mu.Unlock()
		return
	}
	s.seen[instance+"|"+epoch] = true
	if !s.active {
		s.mu.Unlock()
		// A restart (or a late first boot) runs the same sync scoped to its planet.
		safego.Go("connector ready resync", func() { runStartupSync(scopeForInstance(instance), true, "") })
		return
	}
	if protocol != 2 {
		s.blocked[instance] = true
		wake := s.wake
		s.mu.Unlock()
		log.Printf("connector: %s ready with protocol %d (expected 2); never syncing it", instance, protocol)
		select {
		case wake <- struct{}{}:
		default:
		}
		return
	}
	s.ready[instance] = true
	if s.firstReady.IsZero() {
		s.firstReady = time.Now()
	}
	wake := s.wake
	all := s.allReadyLocked()
	total := len(s.expected)
	s.mu.Unlock()

	if version != connectorVersion {
		log.Printf("connector: %s ready on %s but the manager expects %s", instance, version, connectorVersion)
	}
	log.Printf("connector: %s ready (%s, protocol %d)", instance, version, protocol)
	select {
	case wake <- struct{}{}:
	default:
	}
	if all {
		log.Printf("connector: startup pre-sync: all %d instance(s) ready", total)
	}
}

// pollConnectorStartupMissing is the lost-datagram fallback: sync_info with known=true and
// protocol 2 counts as ready while the barrier waits.
func pollConnectorStartupMissing() {
	if registry == nil {
		return
	}
	s := connectorStartup
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return
	}
	missing := []string{}
	for id := range s.expected {
		if !s.ready[id] && !s.blocked[id] {
			missing = append(missing, id)
		}
	}
	wake := s.wake
	s.mu.Unlock()

	for _, id := range missing {
		node, known := registry.Get(id)
		if !known {
			continue
		}
		info, err := syncInfo(node)
		if err != nil || !info.Known || info.Protocol != 2 {
			continue
		}
		s.mu.Lock()
		s.ready[id] = true
		s.mu.Unlock()
		log.Printf("connector: %s answered sync_info; counted as ready", id)
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// ledgerApplyToNode pushes the canonical ledger into one connector side, one item at a
// time. The call is an absolute set, so retrying it is harmless; the manager waits for the
// reply before sending the next item.
func ledgerApplyToNode(node nodes.Node) error {
	planets := []string{}
	side := ""
	switch node.Kind {
	case "planet":
		planets = []string{node.ID}
		side = "planet"
	case "space":
		planets = ledgerExpectedPlanets()
		// The ledger holds a row per side, and each hub is written from its own. Using the
		// planet row here is what recreated the surplus this whole path exists to remove:
		// the space hub was set to the planet's count, and the mirror then returned the
		// difference -- measured 16,500 calcite reappearing on vulcanus with nothing in the
		// log to explain it, because the write that put it there was this one.
		side = "space"
	default:
		return nil
	}
	allKeys := []map[string]any{}
	revision := int64(0)
	for _, planet := range planets {
		items, err := ledgerManifest(planet, side)
		if err != nil {
			return fmt.Errorf("%s %s manifest: %w", planet, side, err)
		}
		// Read the hub once, before writing anything: the ledger is the authority, but a
		// disagreement has to be judged against what the hub actually holds, and a runaway
		// has to stop the instance before the write lands rather than after it.
		held, readOK := readHubCargo(node, planet)
		if !readOK {
			// A read that failed is not a hub holding nothing. Writing blind would correct
			// every item against a fabricated zero and log a false warning about each, so the
			// planet is skipped and said to be skipped.
			ledgerLogf("ERROR: could not read the %s hub. Action: no items applied to it this pass", planet)
			continue
		}

		applied := 0
		for _, item := range items {
			// The ledger is the authority, but only for what it actually holds: a row it has
			// never recorded is skipped rather than written as 0, which is how a full hub
			// was emptied on a start.
			known, recorded := ledgerCargoRow(planet, side, item.Item, item.Quality)
			if !recorded {
				continue
			}

			verdict := judgeLedgerItem(planet, side, item.Item, item.Quality,
				held[item.Item+"\x00"+ledgerQuality(item.Quality)], known, recorded)
			if verdict.Shutdown {
				ledgerShutdownInstance(planet, verdict.Reason)
				return nil
			}
			if !verdict.Correct {
				continue
			}

			var reply struct {
				OK bool `json:"ok"`
			}
			if err := callSync(node, "ledger_apply_item", &reply, map[string]any{
				"planet": planet, "item": item.Item, "quality": item.Quality, "count": verdict.Count,
			}); err != nil {
				return fmt.Errorf("%s %s %s/%s: %w", node.ID, planet, item.Item, item.Quality, err)
			}
			if !reply.OK {
				ledgerLogf("ERROR: %s refused %s %s/%s. Action: not applied", node.ID, planet, item.Item, item.Quality)
				continue
			}
			applied++
		}
		for _, item := range items {
			allKeys = append(allKeys, map[string]any{
				"planet": planet, "item": item.Item, "quality": item.Quality,
			})
		}
		expectedTotal, _ := ledgerTotal(planet, side)
		var verify struct {
			OK    bool  `json:"ok"`
			Total int64 `json:"total"`
		}
		if err := callSync(node, "ledger_total", &verify, map[string]any{"planet": planet}); err != nil {
			log.Printf("ledger: %s %s verify: %v", node.ID, planet, err)
		} else if !verify.OK || verify.Total != expectedTotal {
			log.Printf("ledger: %s %s verify mismatch: expected %d, read %d", node.ID, planet, expectedTotal, verify.Total)
		}
		if latest := ledgerRevision(planet); latest > revision {
			revision = latest
		}
		if applied > 0 {
			log.Printf("ledger: %s %s applied %d item(s)", node.ID, planet, applied)
		}
	}

	var manifestReply struct {
		OK bool `json:"ok"`
	}
	if err := callSync(node, "sync_set_manifest", &manifestReply, map[string]any{
		"keys": allKeys, "revision": revision,
	}); err != nil {
		log.Printf("ledger: %s sync manifest: %v", node.ID, err)
	}
	return nil
}

func awaitConnectorStartup(timeout time.Duration) {
	s := connectorStartup
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return
	}
	wake := s.wake
	s.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		s.mu.Lock()
		if !s.active {
			s.mu.Unlock()
			return
		}
		all := s.allReadyLocked()
		missing := []string{}
		for id := range s.expected {
			if !s.ready[id] {
				missing = append(missing, id)
			}
		}
		total := len(s.expected)
		s.mu.Unlock()

		if all {
			log.Printf("connector: startup pre-sync: all %d instance(s) ready", total)
			return
		}
		select {
		case <-wake:
		case <-ticker.C:
			pollConnectorStartupMissing()
		case <-timer.C:
			sort.Strings(missing)
			log.Printf("connector: startup pre-sync timed out; missing %s", strings.Join(missing, ", "))
			return
		}
	}
}

// discardConnectorStartup drops the startup state without applying its queued events. A
// stop or a kill uses this: those events describe a world that is being shut down, and
// mirroring them synchronously is both wrong and a way to block the stop on a dead server.
func discardConnectorStartup() {
	s := connectorStartup
	s.mu.Lock()
	s.active = false
	s.queue = nil
	wake := s.wake
	s.mu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func endConnectorStartup() {
	s := connectorStartup
	s.mu.Lock()
	was := s.active
	s.active = false
	queue := s.queue
	s.queue = nil
	wake := s.wake
	s.mu.Unlock()

	// Connector pushes that arrived while the sync ran are applied now, in order.
	for _, state := range queue {
		mirrorConnectorState(state)
	}
	if was {
		log.Printf("connector: startup pre-sync finished; event mirroring resumed")
	}
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func noteConnectorBaySeq(planet, role string, seq uint64) bool {
	key := planet + "|" + role
	connectorBaySeqMu.Lock()
	defer connectorBaySeqMu.Unlock()
	last := connectorBaySeq[key]
	jumped := last > 0 && seq > last+1
	connectorBaySeq[key] = seq
	return jumped
}

func setConnectorBaySeq(planet, role string, seq uint64) {
	key := planet + "|" + role
	connectorBaySeqMu.Lock()
	connectorBaySeq[key] = seq
	connectorBaySeqMu.Unlock()
}

const connectorWeightTolerance = 0.01

func connectorTarget(role, planet string) (nodes.Node, bool) {
	if registry == nil {
		return nodes.Node{}, false
	}
	switch role {
	case "planet":
		return registry.Get("space")
	case "space":
		return registry.Get(planet)
	}
	return nodes.Node{}, false
}

// handleConnectorUDP is called from the UDP switch for the connector kinds.
func handleConnectorUDP(kind string, raw []byte) {
	switch kind {
	case "connector_state":
		var state connectorState
		if err := json.Unmarshal(raw, &state); err != nil {
			return
		}
		handleConnectorState(state)

	case "connector_pod":
		var event struct {
			ID        string         `json:"id"`
			Planet    string         `json:"planet"`
			Role      string         `json:"role"`
			Direction string         `json:"direction"`
			Cargo     []platformItem `json:"cargo"`
			Weight    *float64       `json:"weight"`
			Recent    []struct {
				ID        string         `json:"id"`
				Planet    string         `json:"planet"`
				Role      string         `json:"role"`
				Direction string         `json:"direction"`
				Cargo     []platformItem `json:"cargo"`
				Weight    *float64       `json:"weight"`
			} `json:"recent"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return
		}
		handleConnectorPod(event.ID, event.Planet, event.Role, event.Direction, event.Cargo)
		// The push carries the last few events with it, so one dropped datagram — or ten of
		// them — cannot lose a delta: every event rides along until it has been applied. The
		// dedupe by id makes a replay harmless.
		for _, earlier := range event.Recent {
			handleConnectorPod(earlier.ID, earlier.Planet, earlier.Role, earlier.Direction, earlier.Cargo)
		}

	case "connector_deleted":
		var event struct {
			Planet string `json:"planet"`
			Role   string `json:"role"`
			Reason string `json:"why"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return
		}
		handleConnectorDeleted(event.Planet, event.Role, event.Reason)

	case "connector_bay":
		var event struct {
			Planet string `json:"planet"`
			Role   string `json:"role"`
			Action string `json:"action"`
			Offset string `json:"offset"`
			Clock  uint64 `json:"clock"`
			Seq    uint64 `json:"seq"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return
		}
		handleConnectorBay(event.Planet, event.Role, event.Action, event.Offset, event.Clock, event.Seq)

	case "connector_ready":
		var event struct {
			Instance    string `json:"instance"`
			Role        string `json:"role"`
			Version     string `json:"version"`
			Protocol    int    `json:"protocol"`
			OriginEpoch string `json:"origin_epoch"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return
		}
		handleConnectorReady(event.Instance, event.Role, event.Version, event.Protocol, event.OriginEpoch)

	// Research levels, the same shape as cargo: a push from one planet, applied to the
	// ledger's canonical value, with the planets behind it raised to it.
	case "research_level":
		var event struct {
			Instance string `json:"instance"`
			Tech     string `json:"tech"`
			Level    int    `json:"level"`
			Current  string `json:"current"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return
		}
		ledgerApplyResearchLevel(event.Instance, event.Tech, event.Level, true)
		if event.Current != "" {
			ledgerNoteResearchCurrent(event.Instance, event.Current)
		}

	case "research_event":
		// A finished research, a level-up, a cancel: the fast path. A cancel or a queue
		// edit is not a level, so only the kinds that raise one are applied.
		var event struct {
			Instance string `json:"instance"`
			Event    string `json:"event"`
			Tech     string `json:"tech"`
			Level    int    `json:"level"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return
		}
		if event.Event == "researched" || event.Event == "research-started" {
			ledgerApplyResearchLevel(event.Instance, event.Tech, event.Level, true)
		}

	case "research":
		// The once-a-second progress push. It carries which research this planet is on and
		// at what level, which is what the page shows; progress itself is not synced.
		var event struct {
			Instance string `json:"instance"`
			Tech     string `json:"tech"`
			Level    int    `json:"level"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return
		}
		if event.Tech != "" {
			ledgerNoteResearchCurrent(event.Instance, event.Tech)
			ledgerApplyResearchLevel(event.Instance, event.Tech, event.Level, true)
		}

	case "sync_probe":
		var event struct {
			Instance string `json:"instance"`
			Origin   string `json:"origin"`
			Planet   string `json:"planet"`
			Side     string `json:"side"`
			Item     string `json:"item"`
			Quality  string `json:"quality"`
			Count    int64  `json:"count"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return
		}
		instance := event.Instance
		if instance == "" {
			instance = event.Origin
		}
		if registry == nil {
			return
		}
		target, known := registry.Get(instance)
		if !known || event.Planet == "" || event.Item == "" {
			return
		}
		// The ledger is the authority, and it holds a row per side. A hub is compared with ITS
		// OWN row: the two sides hold different amounts by design -- one has shipped some away
		// and the other has not -- so judging a space reading against the planet row and then
		// writing the planet's number into the space row makes the space row permanently wrong.
		// Measured: the space-side vulcanus hub held 31,004 calcite while its row said 45,880,
		// the planet's count, copied there by this very line.
		side := event.Side
		if side != "space" {
			side = "planet"
		}
		knownCount, recorded := ledgerCargoRow(event.Planet, side, event.Item, event.Quality)
		verdict := judgeLedgerItem(event.Planet, event.Side, event.Item, event.Quality, event.Count, knownCount, recorded)
		if verdict.Shutdown {
			safego.Go("ledger shutdown", func() { ledgerShutdownInstance(instance, verdict.Reason) })
			return
		}
		if !verdict.Correct {
			return
		}
		safego.Go("ledger correction", func() {
			var reply struct {
				OK bool `json:"ok"`
			}
			if err := callSync(target, "ledger_apply_item", &reply, map[string]any{
				"planet": event.Planet, "item": event.Item, "quality": event.Quality, "count": verdict.Count,
			}); err != nil {
				ledgerLogf("ERROR: correction %s %s/%s failed: %v. Action: not applied", instance, event.Item, event.Quality, err)
			}
			// The hub on the probing side now holds the ledger's count, so the row that side
			// is read from records it. Without this the space row keeps its own history and
			// the two rows drift apart for good: measured 7 items on nauvis, 5 on aquilo.
			ledgerRecordCargoItem(event.Side, event.Planet, event.Item, event.Quality, verdict.Count)
		})
	}
}

// handleConnectorBay mirrors one bay build or remove to the counterpart. It is a single
// entity at a known offset, not a full layout comparison; the whole shape is only sent on
// boot/reconcile. The clock keeps a build/remove pair in order when UDP reorders them.
func handleConnectorBay(planet, role, action, offset string, clock, seq uint64) {
	if planet == "" || (action != "build" && action != "remove") || offset == "" {
		return
	}
	if role != "planet" && role != "space" {
		return
	}
	if connectorStartupActive() {
		log.Printf("connector: %s %s bay %s during the startup pre-sync; dropped", planet, role, action)
		return
	}
	target, known := connectorTarget(role, planet)
	if !known {
		log.Printf("connector: %s %s bay %s has no counterpart", planet, role, action)
		return
	}

	safego.Go("connector bay", func() {
		lock := connectorLock(planet)
		lock.Lock()
		defer lock.Unlock()

		// The two sides have independent logical clocks. Keying this by planet meant a
		// planet build could be discarded because the space clock had moved further ahead,
		// even though the build was new. Only compare a side with itself.
		bayKey := planet + "|" + role
		connectorBayMu.Lock()
		if clock < connectorBayClock[bayKey] {
			connectorBayMu.Unlock()
			return
		}
		connectorBayClock[bayKey] = clock
		connectorBayMu.Unlock()

		if noteConnectorBaySeq(planet, role, seq) {
			log.Printf("connector: %s %s bay seq jumped to %d; reconciling", planet, role, seq)
			safego.Go("connector bay resync", func() { reconcileConnector(planet, false) })
		}

		fn := "connector_build_bay"
		if action == "remove" {
			fn = "connector_remove_bay"
		}
		raw, err := callMod(target, fn, map[string]any{
			"planet": planet,
			"offset": offset,
		})
		if err != nil {
			log.Printf("connector: %s %s bay %s at %s failed: %v", planet, target.ID, action, offset, err)
			return
		}
		var reply struct {
			OK      bool   `json:"ok"`
			Created bool   `json:"created"`
			Existed bool   `json:"existed"`
			Removed int    `json:"removed"`
			Error   string `json:"error"`
		}
		if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&reply); err != nil || !reply.OK {
			log.Printf("connector: %s %s bay %s at %s refused: %s %v", planet, target.ID, action, offset, reply.Error, err)
			return
		}
		log.Printf("connector: %s %s bay %s at %s ok", planet, target.ID, action, offset)
	})
}

func handleConnectorState(state connectorState) {
	if state.Planet == "" || (state.Role != "planet" && state.Role != "space") {
		return
	}
	// The boot push is data for the pre-sync, not an edit to apply. Record it and let the
	// sweep decide; otherwise a half-loaded space side can erase the planet's requests
	// before the planet's hub has even been read.
	if connectorStartupActive() {
		if state.Exists {
			connectorMu.Lock()
			connectorStates[state.Planet] = &connectorRecord{
				Planet:  state.Planet,
				Clock:   state.Clock,
				Role:    state.Role,
				State:   state,
				Updated: time.Now().UTC(),
			}
			connectorMu.Unlock()
			s := connectorStartup
			s.mu.Lock()
			s.queue = append(s.queue, state)
			s.mu.Unlock()
		}
		return
	}
	// A missing platform is not an empty platform. Applying an empty state to the
	// counterpart would wipe it; make sure both sides exist instead.
	if !state.Exists {
		ensureConnector(state.Planet)
		return
	}

	connectorMu.Lock()
	connectorStates[state.Planet] = &connectorRecord{
		Planet:  state.Planet,
		Clock:   state.Clock,
		Role:    state.Role,
		State:   state,
		Updated: time.Now().UTC(),
	}
	connectorMu.Unlock()

	if !connectorStartupActive() {
		if err := ledgerApplyState(state); err != nil {
			log.Printf("ledger: %s %s state: %v", state.Planet, state.Role, err)
		}
	}

	// Live edits are owner-aware: the planet owns incoming, the space side owns outgoing.
	// Comparing one global clock dropped planet pad edits whenever the space side had bumped
	// its own clock further ahead, so a landing-pad change never reached its space copy.
	// mirrorConnectorState sends only the owner's list to the counterpart and corrects drift
	// on the owner's own side, without letting either side overwrite the other's list.
	stored := state
	safego.Go("connector state mirror", func() {
		lock := connectorLock(stored.Planet)
		lock.Lock()
		defer lock.Unlock()
		mirrorConnectorState(stored)
	})
}

// applyConnector writes the canonical state to one side and compares the weight that comes
// back. The apply is the receipt: a mismatch means the two hubs do not hold the same cargo.
func applyConnector(target nodes.Node, state connectorState, preferPlanet bool) {
	payload := map[string]any{
		"planet":       state.Planet,
		"role":         state.Role,
		"clock":        state.Clock,
		"incoming":     state.Incoming,
		"outgoing":     state.Outgoing,
		"pad":          state.Pad,
		"cargo":        state.Cargo,
		"has_cargo":    state.HasCargo,
		"has_requests": state.HasRequests,
		"bays":         state.Bays,
		"layout":       state.Layout,
	}
	raw, err := callMod(target, "connector_apply", payload)
	if err != nil {
		log.Printf("[%s]: connector apply failed for %s: %v", target.ID, state.Planet, err)
		return
	}

	var reply connectorApplyReply
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&reply); err != nil {
		log.Printf("[%s]: connector apply reply is unreadable: %v", target.ID, err)
		return
	}
	if !reply.OK {
		log.Printf("[%s]: connector apply refused %s: %s", target.ID, state.Planet, reply.Error)
		return
	}
	logConnectorReply(reply, state.Planet, target.ID)

	if state.Weight != nil && reply.Weight != nil {
		if math.Abs(*state.Weight-*reply.Weight) > connectorWeightTolerance {
			log.Printf("connector: %s %s weight %.3f != %.3f after state apply",
				state.Planet, target.ID, *state.Weight, *reply.Weight)
			// Off this goroutine: the resync takes the planet lock, and this apply holds it.
			if connectorResyncEnabled {
				safego.Go("connector resync", func() { reconcileConnector(state.Planet, preferPlanet) })
			}
		}
	}
}

// handleConnectorPod applies one pod delta to the counterpart. Cargo is a delta in both
// directions: add for a delivery, remove for a launch. Weight is deliberately not compared
// here: a pod event is a delta, and the source weight can move again before the counterpart
// finishes applying it. A weight receipt is only meaningful for a full state apply.
func handleConnectorPod(id, planet, role, direction string, cargo []platformItem) {
	if id == "" || planet == "" || (direction != "add" && direction != "remove") || len(cargo) == 0 {
		return
	}
	if connectorStartupActive() {
		log.Printf("connector: %s %s pod during the startup pre-sync; dropped", planet, role)
		return
	}

	// The dedupe has to come FIRST, and it has to cover the ledger.
	//
	// A pod push carries the last ten events with it, so the same event is delivered over and
	// over for a minute. Applying the ledger delta before the dedupe applied it again on every
	// replay: measured on vulcanus, one batch of ten 500-calcite events was re-applied every
	// ten ticks and the hub gained 16,500 calcite that the ledger had just corrected, which is
	// what the runaway guard was eventually firing on. The event ids are the idempotency keys,
	// so the ledger write belongs behind the same guard as the mirror write.
	connectorPodMu.Lock()
	if _, seen := connectorPodDone[id]; seen {
		connectorPodMu.Unlock()
		return
	}
	now := time.Now().UTC()
	connectorPodDone[id] = now
	for key, at := range connectorPodDone {
		if now.Sub(at) > time.Hour {
			delete(connectorPodDone, key)
		}
	}
	connectorPodMu.Unlock()

	if err := ledgerApplyPod(id, planet, role, direction, cargo); err != nil {
		log.Printf("ledger: %s %s pod %s: %v", planet, role, id, err)
	}

	target, known := connectorTarget(role, planet)
	if !known {
		connectorPodMu.Lock()
		delete(connectorPodDone, id)
		connectorPodMu.Unlock()
		return
	}

	sign := int64(1)
	if direction == "remove" {
		sign = -1
	}
	ops := make([]map[string]any, 0, len(cargo))
	for _, item := range cargo {
		if item.Count > 0 {
			ops = append(ops, map[string]any{
				"item": item.Item, "quality": item.Quality, "count": sign * item.Count,
			})
		}
	}
	if len(ops) == 0 {
		return
	}

	safego.Go("connector pod apply", func() {
		lock := connectorLock(planet)
		lock.Lock()
		defer lock.Unlock()

		raw, err := callMod(target, "connector_apply", map[string]any{
			"planet": planet,
			"ops":    ops,
			"id":     id,
		})
		if err != nil {
			// Do NOT forget the id here. A pod event is replayed by the mod for 60 seconds,
			// and forgetting it on a failed apply makes every replay a fresh attempt: against a
			// counterpart that is stopped that never succeeds, and the retries filled the node
			// queue until a fleet stop could not get a job in. Measured: 228 retries a second,
			// starving the /stop that was waiting behind them.
			//
			// A failed apply is not retried on this side at all. The ledger already recorded the
			// delta, and the counterpart is reconciled from the ledger when it is next up, which
			// is a full absolute state rather than a replay of the same delta.
			log.Printf("connector: %s %s %s pod %s not applied (%v); leaving it to the ledger reconcile",
				planet, direction, target.ID, id, err)
			return
		}

		var reply connectorApplyReply
		if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&reply); err != nil || !reply.OK {
			log.Printf("connector: %s pod apply refused: %s %v", planet, reply.Error, err)
			return
		}
		logConnectorReply(reply, planet, target.ID)

		// The counterpart's row has to describe what the counterpart now holds, and only that
		// hub can be read for it: the delta moved the emitting side, so copying that side's row
		// into the other one is arithmetic about the wrong hub. It is also what put the surplus
		// back -- a space hub holding 16,120 calcite had its own row overwritten with the
		// planet's 45,880, and the next mirror returned the difference.
		other := targetSide(role)
		if held, ok := readHubCargo(target, planet); ok {
			for _, item := range cargo {
				if item.Item == "" || item.Count <= 0 {
					continue
				}
				if count, present := held[item.Item+"\x00"+ledgerQuality(item.Quality)]; present {
					ledgerRecordCargoItem(other, planet, item.Item, item.Quality, count)
				}
			}
		}
	})
}

// targetSide is the side of the connector pair a mirror write lands on.
func targetSide(role string) string {
	if role == "planet" {
		return "space"
	}
	return "planet"
}

// handleConnectorDeleted mirrors a deletion and builds both sides again. The window stops
// the counterpart's own deletion event from bouncing back and forth.
func handleConnectorDeleted(planet, role, reason string) {
	if planet == "" || (role != "planet" && role != "space") {
		return
	}
	if connectorStartupActive() {
		log.Printf("connector: %s %s deletion during the startup pre-sync; dropped", planet, role)
		return
	}

	connectorApplyMu.Lock()
	if last, seen := connectorDeleteAt[planet]; seen && time.Since(last) < 15*time.Second {
		connectorApplyMu.Unlock()
		return
	}
	connectorDeleteAt[planet] = time.Now()
	connectorApplyMu.Unlock()

	log.Printf("connector: %s deleted on %s (%s); mirroring the deletion", planet, role, reason)

	safego.Go("connector delete", func() {
		if target, known := connectorTarget(role, planet); known {
			if _, err := callMod(target, "connector_delete", planet); err != nil {
				log.Printf("[%s]: connector delete failed for %s: %v", target.ID, planet, err)
			}
		}
		ensureConnector(planet)
	})
}

// ensureConnector asks both sides to make the connector if it is missing.
func ensureConnector(planet string) {
	space, hasSpace := registry.Get("space")
	planetNode, hasPlanet := registry.Get(planet)
	if hasSpace {
		if _, err := callMod(space, "connector_ensure"); err != nil {
			log.Printf("[%s]: connector ensure failed: %v", space.ID, err)
		}
	}
	if hasPlanet {
		if _, err := callMod(planetNode, "connector_ensure"); err != nil {
			log.Printf("[%s]: connector ensure failed: %v", planetNode.ID, err)
		}
	}
}

// connectorDiagTotal is the diagnostic total: every cargo stack counted once. It is only
// used by the instrumented logs, never by a decision.
func connectorDiagTotal(st *connectorState) int64 {
	if st == nil || !st.HasCargo {
		return -1
	}
	var total int64
	for _, item := range st.Cargo {
		total += int64(item.Count)
	}
	return total
}

// connectorDiagSide names which state the sweep is about to write from.
func connectorDiagSide(st *connectorState, side string) string {
	if st == nil {
		return side + ":absent"
	}
	return side + ":clock=" + strconv.FormatUint(st.Clock, 10)
}

// connectorResyncEnabled switches the absolute-cargo sweep off. The mirror is meant to run
// on pod events only: the sweep rewrote both hubs from a canonical state, which reset the
// hub the game uses to decide whether to launch, so every cycle produced another full
// delivery. Kept as a switch so a one-off repair can still be forced.
const connectorResyncEnabled = false

// resyncConnector is the live repair: the clock decides, with the planet breaking ties.
func resyncConnector(planet string) {
	reconcileConnector(planet, false)
}

// reconcileConnector reads both sides of one planet and applies one canonical state.
//
// preferPlanet is the startup pre-sync: the planet's hub is the source of truth, so its
// state is used even when the space side has a higher clock. If the planet has no hub, the
// space side is left alone and logged rather than overwritten with an empty planet.
// Otherwise the live policy applies: higher clock wins, equal clock is the planet's.
func reconcileConnector(planet string, preferPlanet bool) {
	if registry == nil {
		return
	}
	space, hasSpace := registry.Get("space")
	planetNode, hasPlanet := registry.Get(planet)
	if !hasSpace || !hasPlanet {
		return
	}

	connectorApplyMu.Lock()
	if last, seen := connectorApplyAt[planet]; seen && time.Since(last) < 2*time.Second {
		connectorApplyMu.Unlock()
		return
	}
	connectorApplyAt[planet] = time.Now()
	connectorApplyMu.Unlock()

	lock := connectorLock(planet)
	lock.Lock()
	defer lock.Unlock()

	// Make sure the connector exists before reading it. The mod's set_topology call does
	// this at boot, but the reconcile must not depend on that call landing first.
	ensureConnector(planet)
	// A hubless connector is rebuilt through the mod's retry queue; give that a moment so
	// the space side is a real hub when the planet's state is applied.
	waitForConnectorHub(space, planet, 10*time.Second)

	left := pullConnector(planetNode, planet)
	right := pullConnector(space, planet)

	canonical := chooseConnector(left, right, preferPlanet)
	if canonical == nil {
		ensureConnector(planet)
		return
	}
	canonical = withNewestLayout(canonical, left, right)

	// Diagnostic only: which side is authoritative, what each side held, and what the
	// sweep is about to write onto both. Reason is pre-sync (startup) or resync (live).
	reason := "resync"
	if preferPlanet {
		reason = "pre-sync"
	}
	side := "space"
	if canonical == left {
		side = "planet"
	}
	planetWeight, spaceWeight := "n/a", "n/a"
	if left != nil && left.Weight != nil {
		planetWeight = strconv.FormatFloat(*left.Weight, 'f', 0, 64)
	}
	if right != nil && right.Weight != nil {
		spaceWeight = strconv.FormatFloat(*right.Weight, 'f', 0, 64)
	}
	log.Printf("connector diag: planet=%s reason=%s canonical=%s %s %s planet_total=%d space_total=%d planet_weight=%s space_weight=%s",
		planet, reason, side,
		connectorDiagSide(left, "planet"), connectorDiagSide(right, "space"),
		connectorDiagTotal(left), connectorDiagTotal(right), planetWeight, spaceWeight)
	if preferPlanet && (left == nil || !left.Hub) {
		log.Printf("connector: %s planet hub is missing; not overwriting the space side", planet)
	}

	applyConnector(space, *canonical, preferPlanet)
	applyConnector(planetNode, *canonical, preferPlanet)

	// The sequence read by this sweep is the baseline; a boot push is not a lost packet.
	if left != nil {
		setConnectorBaySeq(planet, "planet", left.BaySeq)
	}
	if right != nil {
		setConnectorBaySeq(planet, "space", right.BaySeq)
	} else if canonical != nil {
		setConnectorBaySeq(planet, "space", canonical.BaySeq)
	}

	after := pullConnector(planetNode, planet)
	other := pullConnector(space, planet)
	if after != nil && other != nil && after.Weight != nil && other.Weight != nil {
		if math.Abs(*after.Weight-*other.Weight) > connectorWeightTolerance {
			log.Printf("connector: %s still differs after the sweep (%.3f vs %.3f)",
				planet, *after.Weight, *other.Weight)
		}
	}
	log.Printf("connector diag: planet=%s after_sweep planet_total=%d space_total=%d planet_weight=%s space_weight=%s",
		planet, connectorDiagTotal(after), connectorDiagTotal(other),
		func() string {
			if after != nil && after.Weight != nil {
				return strconv.FormatFloat(*after.Weight, 'f', 0, 64)
			}
			return "n/a"
		}(),
		func() string {
			if other != nil && other.Weight != nil {
				return strconv.FormatFloat(*other.Weight, 'f', 0, 64)
			}
			return "n/a"
		}())
	if preferPlanet {
		log.Printf("connector: %s pre-sync done (planet -> space)", planet)
	} else {
		log.Printf("connector: %s resynced", planet)
	}
}

// withNewestLayout keeps the shape out of the clock policy. A request clock and a bay
// clock are different facts: the side with the newer clock can still be the side that never
// received a fast bay build.
//
// The entity count is the fallback: if an event mirrored a bay but the other side never
// received it, the side with more cargo bays is the side to believe. BaySeq only breaks a
// count tie, where the higher sequence says which copy saw the latest move/remove.
func withNewestLayout(canonical, left, right *connectorState) *connectorState {
	if canonical == nil || left == nil || right == nil {
		return canonical
	}
	source := canonical
	leftBays, leftCounted := stateBayCount(left)
	rightBays, rightCounted := stateBayCount(right)
	switch {
	case leftCounted && rightCounted && leftBays > rightBays:
		source = left
	case leftCounted && rightCounted && rightBays > leftBays:
		source = right
	case left.BaySeq > right.BaySeq:
		source = left
	case right.BaySeq > left.BaySeq:
		source = right
	}
	if source == canonical {
		return canonical
	}
	out := *canonical
	out.Bays = source.Bays
	out.Layout = source.Layout
	out.BaySeq = source.BaySeq
	return &out
}

func stateBayCount(state *connectorState) (int, bool) {
	if state == nil || state.Bays == nil {
		return 0, false
	}
	return *state.Bays, true
}

// chooseConnector is the one place the two policies are stated.
func chooseConnector(left, right *connectorState, preferPlanet bool) *connectorState {
	if preferPlanet {
		if left != nil && left.Hub {
			return left
		}
		return right
	}
	switch {
	case left != nil && right != nil:
		switch {
		case left.Clock > right.Clock:
			return left
		case right.Clock > left.Clock:
			return right
		default:
			// Equal clocks: the planet side is the tie-breaker.
			return left
		}
	case left != nil:
		return left
	case right != nil:
		return right
	}
	return nil
}

// waitForConnectorHub gives the mod's repair queue time to produce a hub before the read.
func waitForConnectorHub(node nodes.Node, planet string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		state := pullConnector(node, planet)
		if state != nil && state.Hub {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func pullConnector(node nodes.Node, planet string) *connectorState {
	raw, err := callMod(node, "connector_state", planet)
	if err != nil {
		return nil
	}
	var state connectorState
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&state); err != nil {
		return nil
	}
	if !state.Exists {
		return nil
	}
	if state.Planet == "" {
		state.Planet = planet
	}
	return &state
}

// reconcileConnectors is the one sweep: pause the fleet, read every connector on both sides,
// apply the canonical state, then resume. It runs once after a fleet start.
var reconcileMu sync.Mutex

func reconcileConnectors() {
	// One sweep at a time: the startup barrier, a request edit and the manual button can
	// all ask for it, and two writes racing over the same groups is how a request lands
	// on one planet and not the other.
	reconcileMu.Lock()
	defer reconcileMu.Unlock()
	runStartupSync("", true, "")
}

// readHubCargo reads one connector hub's cargo, which is what a ledger apply judges against.
//
// The read is over UDP and does drop, so it is tried more than once and its failure is
// reported separately from its contents: an unreadable hub is not a hub holding nothing, and
// treating it as one would correct every item against a fabricated zero.
func readHubCargo(node nodes.Node, planet string) (map[string]int64, bool) {
	held := map[string]int64{}

	var read struct {
		OK    bool           `json:"ok"`
		Cargo []platformItem `json:"cargo"`
	}
	for attempt := 0; attempt < 3; attempt++ {
		err := callSync(node, "sync_read_cargo", &read, planet)
		if err == nil && read.OK {
			for _, entry := range read.Cargo {
				held[entry.Item+"\x00"+ledgerQuality(entry.Quality)] += entry.Count
			}
			return held, true
		}
	}
	return held, false
}
