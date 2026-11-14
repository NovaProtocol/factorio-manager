package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// Manager side of the derived hub groups.
//
// Incoming is owned by the planet side, Outgoing by the space side. A state from the owner
// is copied in full to the other side; a state from the non-owner is only compared and, if
// it differs, the owner's list is sent back to that same side. Buffer is mirrored by clock:
// higher wins, a tie goes to space. The last known owner lists are also what the startup
// sync fills.

type syncInfoReply struct {
	OK             bool             `json:"ok"`
	Instance       string           `json:"instance"`
	Known          bool             `json:"known"`
	Role           string           `json:"role"`
	Version        string           `json:"version"`
	Protocol       int              `json:"protocol"`
	Tick           uint64           `json:"tick"`
	Planets        []syncPlanetInfo `json:"planets"`
	BufferMigrated map[string]bool  `json:"buffer_migrated"`
}

type syncPlanetInfo struct {
	Planet string `json:"planet"`
	Exists bool   `json:"exists"`
}

type syncSourceEntry struct {
	Kind    string              `json:"kind"`
	ID      any                 `json:"id"`
	Name    string              `json:"name"`
	Planet  string              `json:"planet"`
	Entries platformRequestList `json:"entries"`
}

type syncSourceEntryList []syncSourceEntry

func (list *syncSourceEntryList) UnmarshalJSON(raw []byte) error {
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		*list = nil
		return nil
	}
	return json.Unmarshal(raw, (*[]syncSourceEntry)(list))
}

type syncSourcesReply struct {
	OK       bool                           `json:"ok"`
	Role     string                         `json:"role"`
	Instance string                         `json:"instance"`
	Derived  map[string]platformRequestList `json:"derived"`
	Sources  syncSourceEntryList            `json:"sources"`
	Skipped  []string                       `json:"skipped"`
	Error    string                         `json:"error"`
}

type syncGroupsReply struct {
	OK       bool                `json:"ok"`
	Exists   bool                `json:"exists"`
	Hub      bool                `json:"hub"`
	Incoming platformRequestList `json:"incoming"`
	Outgoing platformRequestList `json:"outgoing"`
	Buffer   platformRequestList `json:"buffer"`
	GroupsOK bool                `json:"groups_ok"`
	Clock    uint64              `json:"clock"`
	Planet   string              `json:"planet"`
	Error    string              `json:"error"`
}

type syncCargoReply struct {
	OK     bool             `json:"ok"`
	Exists bool             `json:"exists"`
	Hub    bool             `json:"hub"`
	Cargo  platformItemList `json:"cargo"`
	Weight *float64         `json:"weight"`
	Planet string           `json:"planet"`
	Error  string           `json:"error"`
}

type syncLayoutReply struct {
	OK     bool   `json:"ok"`
	Exists bool   `json:"exists"`
	Hub    bool   `json:"hub"`
	Bays   *int   `json:"bays"`
	Layout string `json:"layout"`
	BaySeq uint64 `json:"bay_seq"`
	Planet string `json:"planet"`
	Error  string `json:"error"`
}

type syncApplyReply struct {
	OK       bool   `json:"ok"`
	Verified bool   `json:"verified"`
	Error    string `json:"error"`
	Bays     *int   `json:"bays"`
	Layout   string `json:"layout"`
}

// callModTimeout is callMod with an explicit deadline. callMod keeps nodes.WriteTimeout
// for the live paths; the sync calls use ten seconds and their own retry policy.
func callModTimeout(node nodes.Node, timeout time.Duration, fn string, args ...any) (json.RawMessage, error) {
	var envelope struct {
		Output string `json:"output"`
	}
	if err := registry.Post(node, "/call", map[string]any{"fn": fn, "args": args}, &envelope, timeout); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(envelope.Output)
	if raw == "" {
		return nil, fmt.Errorf("%s returned nothing for %s", node.ID, fn)
	}
	return json.RawMessage(raw), nil
}

// callSync retries only transport failures (a timeout is one). A decoded ok=false is a
// refusal, not a retry: the caller turns it into an error and moves on.
func callSync(node nodes.Node, fn string, out any, args ...any) error {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		raw, err := callModTimeout(node, 10*time.Second, fn, args...)
		if err != nil {
			last = err
			time.Sleep(time.Second)
			continue
		}
		if err := json.NewDecoder(bytes.NewReader(raw)).Decode(out); err != nil {
			return err
		}
		return nil
	}
	return last
}

func syncInfo(node nodes.Node) (*syncInfoReply, error) {
	var reply syncInfoReply
	if err := callSync(node, "sync_info", &reply); err != nil {
		return nil, err
	}
	if !reply.OK {
		return nil, fmt.Errorf("%s sync_info failed", node.ID)
	}
	return &reply, nil
}

func syncReadSources(node nodes.Node) (*syncSourcesReply, error) {
	var reply syncSourcesReply
	if err := callSync(node, "sync_read_sources", &reply); err != nil {
		return nil, err
	}
	if !reply.OK {
		return nil, fmt.Errorf("%s sync_read_sources: %s", node.ID, reply.Error)
	}
	return &reply, nil
}

func syncReadGroups(node nodes.Node, planet string) (*syncGroupsReply, error) {
	var reply syncGroupsReply
	if err := callSync(node, "sync_read_groups", &reply, planet); err != nil {
		return nil, err
	}
	if !reply.OK {
		return nil, fmt.Errorf("%s sync_read_groups %s: %s", node.ID, planet, reply.Error)
	}
	return &reply, nil
}

func syncReadCargo(node nodes.Node, planet string) (*syncCargoReply, error) {
	var reply syncCargoReply
	if err := callSync(node, "sync_read_cargo", &reply, planet); err != nil {
		return nil, err
	}
	if !reply.OK {
		return nil, fmt.Errorf("%s sync_read_cargo %s: %s", node.ID, planet, reply.Error)
	}
	return &reply, nil
}

func syncReadLayout(node nodes.Node, planet string) (*syncLayoutReply, error) {
	var reply syncLayoutReply
	if err := callSync(node, "sync_read_layout", &reply, planet); err != nil {
		return nil, err
	}
	if !reply.OK {
		return nil, fmt.Errorf("%s sync_read_layout %s: %s", node.ID, planet, reply.Error)
	}
	return &reply, nil
}

func syncApplyGroups(node nodes.Node, planet string, lists map[string]any) (*syncApplyReply, error) {
	var reply syncApplyReply
	if err := callSync(node, "sync_apply_groups", &reply, planet, lists); err != nil {
		return nil, err
	}
	if !reply.OK {
		return nil, fmt.Errorf("%s sync_apply_groups %s: %s", node.ID, planet, reply.Error)
	}
	return &reply, nil
}

func syncApplyCargo(node nodes.Node, planet string, cargo platformItemList) (*syncApplyReply, error) {
	var reply syncApplyReply
	if err := callSync(node, "sync_apply_cargo", &reply, planet, cargo); err != nil {
		return nil, err
	}
	if !reply.OK {
		return nil, fmt.Errorf("%s sync_apply_cargo %s: %s", node.ID, planet, reply.Error)
	}
	return &reply, nil
}

func syncApplyLayout(node nodes.Node, planet string, bays *int, layout string) (*syncApplyReply, error) {
	var reply syncApplyReply
	if err := callSync(node, "sync_apply_layout", &reply, planet, bays, layout); err != nil {
		return nil, err
	}
	if !reply.OK {
		return nil, fmt.Errorf("%s sync_apply_layout %s: %s", node.ID, planet, reply.Error)
	}
	return &reply, nil
}

// The owner lists, kept per planet. Filled by live pushes and by the startup sync.
var (
	connectorOwnerMu  sync.Mutex
	connectorIncoming = map[string]platformRequestList{}
	connectorOutgoing = map[string]platformRequestList{}
	connectorBufferP  = map[string]bufferRecord{}
	connectorBufferS  = map[string]bufferRecord{}
)

type bufferRecord struct {
	list  platformRequestList
	clock uint64
}

func rememberConnectorLists(state connectorState) {
	connectorOwnerMu.Lock()
	defer connectorOwnerMu.Unlock()
	if state.Role == "planet" {
		connectorIncoming[state.Planet] = state.Incoming
		connectorBufferP[state.Planet] = bufferRecord{list: state.Buffer, clock: state.Clock}
	}
	if state.Role == "space" {
		connectorOutgoing[state.Planet] = state.Outgoing
		connectorBufferS[state.Planet] = bufferRecord{list: state.Buffer, clock: state.Clock}
	}
}

func setConnectorOwnerLists(planet string, incoming, outgoing platformRequestList) {
	connectorOwnerMu.Lock()
	defer connectorOwnerMu.Unlock()
	if incoming != nil {
		connectorIncoming[planet] = incoming
	}
	if outgoing != nil {
		connectorOutgoing[planet] = outgoing
	}
}

// sendList turns a nil list into an empty JSON array: "clear it" and "do not touch it"
// must never be the same message.
func sendList(list platformRequestList) []platformRequest {
	if list == nil {
		return []platformRequest{}
	}
	return []platformRequest(list)
}

func sameRequestList(a, b platformRequestList) bool {
	if len(a) != len(b) {
		return false
	}
	counts := map[string]int64{}
	for _, entry := range a {
		counts[entry.Item+"|"+entry.Quality] = entry.Count
	}
	for _, entry := range b {
		if counts[entry.Item+"|"+entry.Quality] != entry.Count {
			return false
		}
	}
	return true
}

func connectorSideNode(role, planet string) (nodes.Node, bool) {
	if registry == nil {
		return nodes.Node{}, false
	}
	if role == "planet" {
		return registry.Get(planet)
	}
	return registry.Get("space")
}

// mirrorConnectorState is the M3 live rule. It never copies a non-owner's list onward: at
// most it sends the owner's list back to the side that drifted.
func mirrorConnectorState(state connectorState) {
	if registry == nil || state.Planet == "" {
		return
	}
	rememberConnectorLists(state)

	connectorOwnerMu.Lock()
	incoming := connectorIncoming[state.Planet]
	outgoing := connectorOutgoing[state.Planet]
	connectorOwnerMu.Unlock()

	other, hasOther := connectorTarget(state.Role, state.Planet)
	same, hasSame := connectorSideNode(state.Role, state.Planet)

	lists := map[string]any{}
	if state.Role == "planet" {
		lists["incoming"] = sendList(state.Incoming)
		if hasSame && !sameRequestList(state.Outgoing, outgoing) {
			if _, err := syncApplyGroups(same, state.Planet, map[string]any{"outgoing": sendList(outgoing)}); err != nil {
				logConnectorSync("correction", state.Planet, same.ID, err)
			}
		}
	} else {
		lists["outgoing"] = sendList(state.Outgoing)
		if hasSame && !sameRequestList(state.Incoming, incoming) {
			if _, err := syncApplyGroups(same, state.Planet, map[string]any{"incoming": sendList(incoming)}); err != nil {
				logConnectorSync("correction", state.Planet, same.ID, err)
			}
		}
	}

	if hasOther && len(lists) > 0 {
		if _, err := syncApplyGroups(other, state.Planet, lists); err != nil {
			logConnectorSync("mirror", state.Planet, other.ID, err)
		}
	}
}

func logConnectorSync(kind, planet, target string, err error) {
	if err != nil {
		log.Printf("connector: %s %s -> %s failed: %v", kind, planet, target, err)
	}
}

// StartConnectorLayoutAudit catches the one case the bay event cannot: the final build in a
// fast run was the packet UDP dropped, so no sequence gap arrived to trigger a resync.
// Once a minute it counts the cargo bays on both copies; a difference is repaired from the
// side with the higher count, so a missed build does not leave one side a phantom apart.
func StartConnectorLayoutAudit() {
	safeGo("the connector layout audit", func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			safeDo("the connector layout audit", auditConnectorLayouts)
		}
	})
}

// StartConnectorSyncAudit is the recurring repair the live mirror cannot provide. Pod
// deltas are best-effort; a lost datagram, a pod in flight during a save, or a game-side
// inventory edit leaves the two connector hubs apart. Every five minutes the same
// planet-wins read/plan/apply path used at startup compares requests, cargo and layout and
// writes only the differences.
func StartConnectorSyncAudit() {
	safeGo("the connector sync audit", func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			if registry == nil || activeProfileIsSingle() || connectorStartupActive() ||
				firstRunningHosted() == "" {
				continue
			}
			safeDo("the connector sync audit", func() {
				report := runStartupSync("", true, "")
				log.Printf("connector sync audit: %d action(s), %d written, %d failed",
					report.Actions, report.Written, report.Failed)
			})
		}
	})
}

func syncBayCount(layout *syncLayoutReply) (int, bool) {
	if layout == nil || layout.Bays == nil {
		return 0, false
	}
	return *layout.Bays, true
}

func bayCountLabel(count int, counted bool) string {
	if !counted {
		return "unknown"
	}
	return strconv.Itoa(count)
}

func auditConnectorLayouts() {
	if registry == nil || connectorStartupActive() {
		return
	}
	if firstRunningHosted() == "" {
		return
	}
	space, ok := registry.Get("space")
	if !ok || !isRunning(space.ID) {
		return
	}
	for _, node := range registry.Hosted() {
		if node.Kind != "planet" || !isRunning(node.ID) {
			continue
		}
		planetLayout, err := syncReadLayout(node, node.ID)
		if err != nil || planetLayout == nil || !planetLayout.Hub {
			continue
		}
		spaceLayout, err := syncReadLayout(space, node.ID)
		if err != nil || spaceLayout == nil || !spaceLayout.Hub {
			continue
		}
		planetBays, planetCounted := syncBayCount(planetLayout)
		spaceBays, spaceCounted := syncBayCount(spaceLayout)
		if planetLayout.Layout == spaceLayout.Layout &&
			(!planetCounted || !spaceCounted || planetBays == spaceBays) {
			continue
		}
		source := "space"
		switch {
		case planetCounted && spaceCounted && planetBays > spaceBays:
			source = "planet"
		case planetCounted && spaceCounted && spaceBays > planetBays:
			source = "space"
		case planetLayout.BaySeq > spaceLayout.BaySeq:
			source = "planet"
		}
		log.Printf("connector: %s bay audit planet_bays=%s space_bays=%s planet_seq=%d space_seq=%d; reconciling from %s",
			node.ID, bayCountLabel(planetBays, planetCounted), bayCountLabel(spaceBays, spaceCounted),
			planetLayout.BaySeq, spaceLayout.BaySeq, source)
		safeDo("connector layout resync for "+node.ID, func() { reconcileConnector(node.ID, false) })
	}
}
