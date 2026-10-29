package api

import (
	"bytes"
	"encoding/json"
	"log"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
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
	Clock    uint64           `json:"clock"`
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

	connectorLocks sync.Map // planet -> *sync.Mutex
)

func connectorLock(planet string) *sync.Mutex {
	value, _ := connectorLocks.LoadOrStore(planet, &sync.Mutex{})
	return value.(*sync.Mutex)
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
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return
		}
		handleConnectorPod(event.ID, event.Planet, event.Role, event.Direction, event.Cargo, event.Weight)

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
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return
		}
		handleConnectorBay(event.Planet, event.Role, event.Action, event.Offset, event.Clock)
	}
}

// handleConnectorBay mirrors one bay build or remove to the counterpart. It is a single
// entity at a known offset, not a full layout comparison; the whole shape is only sent on
// boot/reconcile. The clock keeps a build/remove pair in order when UDP reorders them.
func handleConnectorBay(planet, role, action, offset string, clock uint64) {
	if planet == "" || (action != "build" && action != "remove") || offset == "" {
		return
	}
	if role != "planet" && role != "space" {
		return
	}
	target, known := connectorTarget(role, planet)
	if !known {
		log.Printf("connector: %s %s bay %s has no counterpart", planet, role, action)
		return
	}

	safeGo("connector bay", func() {
		lock := connectorLock(planet)
		lock.Lock()
		defer lock.Unlock()

		connectorBayMu.Lock()
		if clock < connectorBayClock[planet] {
			connectorBayMu.Unlock()
			return
		}
		connectorBayClock[planet] = clock
		connectorBayMu.Unlock()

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
	// A missing platform is not an empty platform. Applying an empty state to the
	// counterpart would wipe it; make sure both sides exist instead.
	if !state.Exists {
		ensureConnector(state.Planet)
		return
	}

	connectorMu.Lock()
	record := connectorStates[state.Planet]
	if record != nil {
		// A lower clock is an older edit that arrived late.
		if state.Clock < record.Clock {
			connectorMu.Unlock()
			return
		}
		// Equal clock is a genuine conflict: the planet side wins, whichever arrived last.
		if state.Clock == record.Clock && record.Role == "planet" && state.Role == "space" {
			connectorMu.Unlock()
			return
		}
	}
	connectorStates[state.Planet] = &connectorRecord{
		Planet:  state.Planet,
		Clock:   state.Clock,
		Role:    state.Role,
		State:   state,
		Updated: time.Now().UTC(),
	}
	connectorMu.Unlock()

	target, known := connectorTarget(state.Role, state.Planet)
	if !known {
		log.Printf("connector: %s from %s has no counterpart", state.Planet, state.Role)
		return
	}
	// Apply off the UDP reader: an RCON round trip must not stall the queue that the pod
	// and research events also use. The per-planet lock keeps two edits to one connector in
	// order; different planets still run in parallel.
	stored := state
	safeGo("connector state apply", func() {
		lock := connectorLock(stored.Planet)
		lock.Lock()
		defer lock.Unlock()

		connectorMu.Lock()
		record := connectorStates[stored.Planet]
		connectorMu.Unlock()
		if record == nil || record.Clock != stored.Clock || record.Role != stored.Role {
			return // a newer edit won while this one was queued
		}
		applyConnector(target, stored)
	})
}

// applyConnector writes the canonical state to one side and compares the weight that comes
// back. The apply is the receipt: a mismatch means the two hubs do not hold the same cargo.
func applyConnector(target nodes.Node, state connectorState) {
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
			log.Printf("connector: %s %s weight %.3f != %.3f after apply; resyncing",
				state.Planet, target.ID, *state.Weight, *reply.Weight)
			// Off this goroutine: the resync takes the planet lock, and this apply holds it.
			safeGo("connector resync", func() { resyncConnector(state.Planet) })
		}
	}
}

// handleConnectorPod applies one pod delta to the counterpart. Cargo is a delta in both
// directions: add for a delivery, remove for a launch.
func handleConnectorPod(id, planet, role, direction string, cargo []platformItem, weight *float64) {
	if id == "" || planet == "" || (direction != "add" && direction != "remove") || len(cargo) == 0 {
		return
	}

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

	safeGo("connector pod apply", func() {
		lock := connectorLock(planet)
		lock.Lock()
		defer lock.Unlock()

		raw, err := callMod(target, "connector_apply", map[string]any{
			"planet": planet,
			"ops":    ops,
		})
		if err != nil {
			connectorPodMu.Lock()
			delete(connectorPodDone, id)
			connectorPodMu.Unlock()
			log.Printf("connector: %s %s %s failed: %v", planet, direction, target.ID, err)
			return
		}

		var reply connectorApplyReply
		if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&reply); err != nil || !reply.OK {
			log.Printf("connector: %s pod apply refused: %s %v", planet, reply.Error, err)
			return
		}
		logConnectorReply(reply, planet, target.ID)
		if weight != nil && reply.Weight != nil && math.Abs(*weight-*reply.Weight) > connectorWeightTolerance {
			log.Printf("connector: %s weight %.3f != %.3f after a pod; resyncing",
				planet, *weight, *reply.Weight)
			safeGo("connector resync", func() { resyncConnector(planet) })
		}
	})
}

// handleConnectorDeleted mirrors a deletion and builds both sides again. The window stops
// the counterpart's own deletion event from bouncing back and forth.
func handleConnectorDeleted(planet, role, reason string) {
	if planet == "" || (role != "planet" && role != "space") {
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

	safeGo("connector delete", func() {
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

// resyncConnector reads both sides of one planet, picks the canonical state, applies it to
// both and verifies the two weights. This is the only repair path, and it is per planet.
func resyncConnector(planet string) {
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

	left := pullConnector(planetNode, planet)
	right := pullConnector(space, planet)

	var canonical *connectorState
	switch {
	case left != nil && right != nil:
		switch {
		case left.Clock > right.Clock:
			canonical = left
		case right.Clock > left.Clock:
			canonical = right
		default:
			// Equal clocks: the planet side is the tie-breaker.
			canonical = left
		}
	case left != nil:
		canonical = left
	case right != nil:
		canonical = right
	}
	if canonical == nil {
		ensureConnector(planet)
		return
	}

	applyConnector(space, *canonical)
	applyConnector(planetNode, *canonical)

	after := pullConnector(planetNode, planet)
	other := pullConnector(space, planet)
	if after != nil && other != nil && after.Weight != nil && other.Weight != nil {
		if math.Abs(*after.Weight-*other.Weight) > connectorWeightTolerance {
			log.Printf("connector: %s still differs after resync (%.3f vs %.3f)",
				planet, *after.Weight, *other.Weight)
		}
	}
	log.Printf("connector: %s resynced", planet)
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
func reconcileConnectors() {
	if registry == nil {
		return
	}
	hosted := registry.Hosted()
	if len(hosted) == 0 {
		return
	}

	log.Printf("connector: startup reconcile, pausing %d server(s)", len(hosted))
	for _, node := range hosted {
		if _, err := callMod(node, "set_paused", true); err != nil {
			log.Printf("[%s]: could not pause for the reconcile: %v", node.ID, err)
		}
	}
	defer func() {
		for _, node := range hosted {
			if _, err := callMod(node, "set_paused", false); err != nil {
				log.Printf("[%s]: could not resume after the reconcile: %v", node.ID, err)
			}
		}
		log.Printf("connector: startup reconcile done")
	}()

	planets := map[string]bool{}
	for _, node := range hosted {
		if node.Kind == "planet" {
			planets[node.ID] = true
		}
	}
	names := make([]string, 0, len(planets))
	for name := range planets {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, planet := range names {
		resyncConnector(planet)
	}
}
