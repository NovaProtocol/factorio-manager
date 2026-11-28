package api

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/bootstrap"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// The brain: everything that is true of the fleet rather than of one server.
//
// Where each player's body is, which server a player goes to next, the topology
// every node hands to its mod, the shared tech tree, and the saves as one
// artefact. None of it can be worked out from inside a single server, which is
// exactly why it lives here.

var (
	registry *nodes.Registry
	interval time.Duration

	boardMu sync.RWMutex
	board   = map[string]ServerState{}

	bodyMu sync.RWMutex
	body   = map[string]string{}

	// What each server was last *given*, rather than what the fleet's table is: a server
	// that was not running when a change went out has to be given it when it appears, and
	// one fleet-wide record would say it already had it.
	topologyMu   sync.Mutex
	topologySeen = map[string]string{}
	wasUp        = map[string]bool{}

	// Which servers are known to have refused the last push because somebody was connected.
	// The refusal is repeated on every poll until it clears, and saying it once is enough.
	topologyBusy = map[string]bool{}

	// What each server is meant to be doing, when the manager has said so. A stopped server
	// is not a fault; only one that was meant to be running and is not is. Empty means the
	// manager has not formed an opinion yet, and the first poll fills it in from what it finds.
	expectedMu sync.RWMutex
	expected   = map[string]string{}
)

// ServerState is one row of the board: what the manager knows about a node, which
// is its own health plus the state it last cached.
type ServerState struct {
	nodes.Node
	Reachable    bool        `json:"reachable"`
	Destinations int         `json:"destinations,omitempty"`
	Paused       bool        `json:"paused"`
	ReportedMods []nodes.Mod `json:"reported_mods,omitempty"`
	Installed    []nodes.Mod `json:"installed_mods,omitempty"`
	Running      bool        `json:"running"`
	// What this server is meant to be doing. A row that is expected to be stopped is not a
	// fault, and the watchdog must not treat it as one.
	Expected string `json:"expected,omitempty"`
	// An external instance is assumed to exist and work. It has no node, so every field
	// below is assumed rather than read.
	External   bool           `json:"external,omitempty"`
	Version    string         `json:"version,omitempty"`
	Identified bool           `json:"identified"`
	UptimeSec  int            `json:"uptime_seconds"`
	Players    []nodes.Player `json:"players,omitempty"`
	Tick       *uint64        `json:"tick,omitempty"`
	UPS        *float64       `json:"ups,omitempty"`
	// The Factorio process's resident memory, from the node's /proc sample. Zero when the
	// server is stopped or the node has not polled yet.
	RAMMiB float64 `json:"ram_mib"`
	// What the world is running at, as the game itself reports it. The dial address is the
	// one a player is told to use, which the owner may have chosen on the settings page
	// rather than the one the topology was configured with.
	Speed       *float64 `json:"speed,omitempty"`
	DialAddress string   `json:"dial_address,omitempty"`
	CacheAge    int      `json:"cache_age_seconds"`
	Error       string   `json:"error,omitempty"`
}

// SetRegistry wires the manager to the servers it manages. main calls it before
// the router exists.
func SetRegistry(list *nodes.Registry) {
	registry = list
	interval = bootstrap.GetConfig().PollEvery()

	// A node master owns its instances' API ports. Taking them from it means the seed does
	// not have to repeat them, and an instance created at runtime is adopted on a restart.
	reconcileWithMaster()
}

// StartPoller runs the fleet's own loop: refresh the board, push what changed, and
// merge the research. The manager polls; it never makes a game do work on demand.
func StartPoller() {
	safeGo("the fleet poll", func() {
		// One pass before the first sleep, so the interface has rows the moment it
		// is opened rather than a table of "not polled yet".
		safeDo("a fleet poll", runPoll)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			// One bad poll is a log line; it must not end the loop that drives the fleet.
			safeDo("a fleet poll", runPoll)
		}
	})
}

func runPoll() {
	states := map[string]ServerState{}

	for _, node := range registry.List() {
		state := ServerState{Node: node}

		if node.External {
			// Never contacted. The owner said an instance exists there and works, so that is
			// what the board shows: a destination and a map button, not a thing to poll.
			state.Reachable = true
			state.Running = true
			state.External = true
			state.Expected = "running"
			state.DialAddress = dialAddress(node)
			states[node.ID] = state
			continue
		}

		health, err := registry.Health(node)
		if err != nil {
			state.Error = err.Error()
			states[node.ID] = state
			continue
		}

		state.Reachable = true
		state.Running = health.Running

		// The first poll after a manager restart learns the state rather than assuming one:
		// a server the owner left stopped is not a crash waiting to be caught.
		if expectedFor(node.ID) == "" {
			if health.Running {
				setExpected(node.ID, "running")
			} else {
				setExpected(node.ID, "stopped")
			}
		}
		state.Expected = expectedFor(node.ID)

		state.Installed = health.InstalledMods
		state.Version = health.Version
		state.Identified = health.Identified
		state.UptimeSec = health.UptimeSec
		state.CacheAge = health.CacheAgeSec
		state.DialAddress = dialAddress(node)

		if health.Running {
			cached, err := registry.State(node)
			if err != nil {
				state.Error = err.Error()
			} else {
				if cached.Telemetry != nil {
					state.Destinations = cached.Telemetry.Destinations
					state.Paused = cached.Telemetry.Paused
					state.Players = cached.Telemetry.Players
					tick := cached.Telemetry.Tick
					state.Tick = &tick

					// What the world is running at, and what the machine is actually
					// managing. The mod reports the speed itself; a node running an older
					// mod reports only its UPS target, which is game.speed * 60, so that is
					// divided back out rather than left as the speed.
					state.UPS = cached.Telemetry.UPS
					state.RAMMiB = cached.Telemetry.RSSMiB
					if cached.Telemetry.Speed != nil {
						state.Speed = cached.Telemetry.Speed
					} else if cached.Telemetry.UPSTarget > 0 {
						speed := cached.Telemetry.UPSTarget / 60
						state.Speed = &speed
					}
				}
				// Bodies are no longer inferred from telemetry: each server gives a player
				// its own body on its own surface, so a join has no fleet-wide decision.
				harvestEvents(node)
			}
		}

		// A server that is down has no game to ask, so its row shows what it will be set to
		// when it starts: the number the manager is holding for it. A server that is running
		// shows what the game itself reports, even when that is not what was asked for.
		if !state.Running && state.Speed == nil {
			if speed, stored := storedSpeedOf(node.ID); stored {
				state.Speed = &speed
			}
		}

		// A running server that is not at its stored speed has it put back.
		//
		// The attempt made when a server starts can miss: on a big save RCON is not up for a
		// long while, and the game writes its speed to nothing, so a restart outside that
		// window left the world at 1x with nothing to say so. This is the poll that notices,
		// and it notices on the server after the one that restarted too.
		if state.Running && state.Speed != nil && !state.Paused {
			if stored, has := storedSpeedOf(node.ID); has && !sameSpeed(*state.Speed, stored) {
				safeGo("a stored speed", func() { applyStoredSpeed(node.ID, stored) })
			}
		}

		states[node.ID] = state
	}

	boardMu.Lock()
	board = states
	boardMu.Unlock()

	// The same pass that fills the board decides what the fleet does about a server that
	// is missing from it.
	watchdog(states)

	// The platform list is no longer pushed on this pass. The connector mirror is
	// event-driven; a whole-list push is what destroyed a platform created between the read
	// and the apply. See connector.go.

	pushTopology()
	if !activeProfileIsSingle() {
		mergeResearch(states)
	}

	// The mod set moves on the same guard: it is pushed when it changed, which
	// includes the first poll after a restart, so a node that is new or has lost its
	// copy is given the set rather than waiting for somebody to press a button.
	pushFleetMods()
}

// noteBodies records where a body is, from the only source that actually knows.
func noteBodies(serverID string, telemetry *nodes.Telemetry) {
	if telemetry == nil {
		return
	}
	ensureBodies()

	// A viewer's character is a copy from their real home's save. It is held by this world
	// but it is not this player's body, and claiming it here is what moved a body onto every
	// server its owner visited.
	viewing := map[string]bool{}
	for _, player := range telemetry.Players {
		if player.Viewing {
			viewing[player.Name] = true
		}
	}

	// A body found in a save only fills in a body nobody has recorded. Several servers hold
	// copies of the same character, so one of them cannot outrank the manager's answer; that
	// answer is persisted across restarts.
	for _, name := range telemetry.Bodies {
		if name != "" && !viewing[name] {
			claimBody(name, serverID, false)
		}
	}

	// A player standing at home with a character is a body too, but it is not an explicit
	// decision either: the manager's stored body wins, and this only helps a new player.
	for _, player := range telemetry.Players {
		if player.HasBody && !player.Viewing && player.Name != "" {
			claimBody(player.Name, serverID, false)
		}
	}
}

// claimBody records where a player's body is.
//
// Definitive means a save holds the character, and that wins: it is the answer to "where is this
// player's body", so a claim from a planet they merely joined cannot move it. The claim only
// fills in a body nobody has spoken for, which is how a genuinely new player gets one.
func claimBody(player, serverID string, definitive bool) {
	ensureBodies()
	bodyMu.Lock()
	previous, known := body[player]
	if definitive || !known {
		body[player] = serverID
	} else {
		bodyMu.Unlock()
		return
	}
	bodyMu.Unlock()

	changed := !known || previous != serverID
	if changed {
		log.Printf("body: %s is on %s", player, serverID)
		saveBodies()
		pushBody(player)
	}
}

func harvestEvents(node nodes.Node) {
	events, err := registry.Events(node)
	if err != nil {
		return
	}

	for _, event := range events {
		// A research event names a technology and no player; a join names a player
		// and no technology. One line that carried neither would be noise.
		subject := event.Player
		if subject == "" {
			subject = event.Tech
		}
		log.Printf("event: %s %s on %s", event.Kind, subject, node.ID)

		// A join has no body decision. The server the player joined gives them their body on
		// its own surface; the manager no longer records or pushes a cross-server home.

		// The map button is an explicit decision about where the body is going. An external
		// instance cannot report it, so the manager records it here; a hosted one confirms it
		// from its own save on the next poll.
		if event.Kind == "connect" && event.Player != "" && event.Target != "" {
			claimBody(event.Player, event.Target, true)
		}

		// A server that has just started a research is a planet saying which research the
		// fleet should be on. Ordered by the tick the game reported, so when two planets
		// pick different ones the later choice is the one everybody follows.
		if event.Kind == "research-started" {
			noteSelection(event.Tech, event.Tick)
		}
	}
}

// destinationTable is what a node's mod is told about the other servers: each one's id, name,
// the address a *player* dials, and its kind.
//
// The address is the owner's choice where they have made one, not the address the manager
// reaches the node on: a fleet dials its servers by container name or loopback, which no
// player's game can use. The mod hands this address to a player it sends to another planet, so
// getting it from anywhere else is how the mod came to name a different machine entirely.
func destinationTable() map[string]map[string]any {
	topology := registry.Topology()

	for _, node := range registry.List() {
		if entry, known := topology[node.ID]; known {
			entry["address"] = dialAddress(node)
		}
	}

	return topology
}

// topologySignature renders a destination table as a stable string, so "did this change" has
// an answer that does not depend on map iteration order. JSON is the renderer because it
// sorts map keys and carries the surface forms without a hand-written format.
func topologySignature(topology map[string]map[string]any) string {
	encoded, err := json.Marshal(topology)
	if err != nil {
		return fmt.Sprintf("%v", topology)
	}
	return string(encoded)
}

// pushTopology hands every running node the destination table for its mod.
//
// Only when it changed: re-sending the same table on every poll fills six servers'
// logs with identical commands, and Lua shuffles the key order so they do not even
// look identical on the way past.
// reportedDestinations is how many other servers the last poll saw a node's mod holding,
// and whether the node said anything at all.
//
// A node whose mod does not answer reports nothing, and nothing is not zero: reading it as
// zero would have the manager send the whole topology again every poll, for as long as the
// mod is unhappy.
func reportedDestinations(id string) (int, bool) {
	boardMu.RLock()
	defer boardMu.RUnlock()

	state, known := board[id]
	if !known || !state.Reachable {
		return 0, false
	}
	return state.Destinations, state.Destinations > 0 || state.Running
}

// skippedReason is why the mod refused a world change, or "" when it took the push.
//
// The node hands back the mod's own answer, JSON inside "output". Since 0.30.0 the mod
// refuses a topology change while anybody is connected -- an RCON-driven world change is not
// replicated to a client, and the next crc comparison desyncs it -- and answering the request
// with 200 does not make it applied. Reading the answer is what stops a busy planet being
// left on an old destination table with nothing said about it.
func skippedReason(output string) string {
	var answer struct {
		Skipped string `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(output), &answer); err != nil {
		return ""
	}
	return answer.Skipped
}

func pushTopology() {
	// A solo connector is a telemetry and speed endpoint, not a router. Sending it the fleet
	// topology would make it offer planet jumps and build planet connectors for a world that
	// is one save. The mod treats an empty topology as single mode.
	if activeProfileIsSingle() {
		return
	}

	topology := destinationTable()
	signature := topologySignature(topology)

	topologyMu.Lock()
	defer topologyMu.Unlock()

	pushed := 0
	// Every instance is a destination, external included; only hosted ones can be told.
	all := registry.List()
	hosted := registry.Hosted()

	for _, node := range hosted {
		running := isRunning(node.ID)

		// A server that has just appeared has been told nothing, whatever the manager
		// remembers: a container that was recreated, or a save that is new, has no
		// topology at all until somebody sends it one.
		fresh := running && !wasUp[node.ID]
		wasUp[node.ID] = running

		// What the node says it holds decides this, not what the manager remembers
		// sending it. A world created a moment ago knows none of the others, and catching
		// that between two polls is not something a poll can promise.
		expected := len(all) - 1
		reported, saidSomething := reportedDestinations(node.ID)
		needsIt := !saidSomething || reported != expected

		if !running || (!fresh && topologySeen[node.ID] == signature && !needsIt) {
			continue
		}

		var answer struct {
			Output string `json:"output"`
		}
		if err := registry.Post(node, "/topology", map[string]any{"servers": topology}, &answer, nodes.WriteTimeout); err != nil {
			continue
		}

		// A refusal is not an application. The signature stays unrecorded, so the next poll
		// sends it again, and the reason is said once rather than every few seconds until it
		// clears.
		if reason := skippedReason(answer.Output); reason != "" {
			if !topologyBusy[node.ID] {
				topologyBusy[node.ID] = true
				log.Printf("topology: %s is not applying it yet (%s), will retry", node.ID, reason)
			}
			continue
		}

		topologyBusy[node.ID] = false
		topologySeen[node.ID] = signature
		pushed++
	}

	if pushed > 0 {
		log.Printf("topology: pushed to %d/%d servers", pushed, len(hosted))
	}
}

// pushBody tells every node where a player's body is, so each one can decide on
// join whether that player is at home or only looking.
//
// Through the node's own mod call, never `/c`: a script command marks the save as
// cheated and echoes into the chat, and this runs on every join.
func pushBody(player string) {
	if registry == nil {
		return
	}
	ensureBodies()
	bodyMu.RLock()
	serverID, known := body[player]
	bodyMu.RUnlock()

	location := ""
	if known {
		location = serverID
	}

	for _, node := range registry.Hosted() {
		if !isRunning(node.ID) {
			continue
		}

		// An empty location means "not here" on every server: the node turns it into
		// nil, which the mod reads as "this player has no body on this server".
		_ = registry.Post(node, "/body", map[string]string{"player": player, "server": location}, nil, nodes.WriteTimeout)
	}
}

func isRunning(id string) bool {
	boardMu.RLock()
	defer boardMu.RUnlock()
	return board[id].Reachable && board[id].Running
}

// firstRunningHosted names a hosted server the manager's own board says is up, or "".
//
// The board is the manager's knowledge, so this answers without contacting a node: a fleet
// whose containers are gone reads as "nothing is running" immediately rather than waiting on
// six calls that cannot connect. External instances are not hosted and never count.
func firstRunningHosted() string {
	for _, node := range registry.Hosted() {
		if isRunning(node.ID) {
			return node.ID
		}
	}
	return ""
}

// isReachable is a node that is there, whether or not its game is up.
func isReachable(id string) bool {
	boardMu.RLock()
	defer boardMu.RUnlock()
	return board[id].Reachable
}

// The shared tech tree.
//
// One tree in Space Age, one copy per save after the split, so without this each
// planet researches in isolation and a player who moves loses what they earned.
//
// Progress is summed, not taken from whichever planet is furthest along. Science
// produced on a planet is real work by real labs, and discarding it because another
// planet happened to be ahead is how a split world quietly steals from its players.
// Each server's contribution is what it has added since the manager last wrote the
// shared value into it, which is why the value pushed to each server is remembered
// separately.
type researchMerger struct {
	mu sync.Mutex

	current string             // the technology the fleet is on
	shared  map[string]float64 // technology -> accumulated progress
	pushed  map[string]map[string]float64
	known   map[string]map[string]bool // server -> technology -> already marked done there
	done    map[string]bool            // every technology anyone has finished

	// The fleet's research is a *selection*, and the newest one wins: a player picking a
	// research on any planet is picking it for the fleet, exactly as one force would
	// behave. `chosenAt` is the tick of the change that was adopted, so a later change
	// anywhere replaces it.
	chosenAt uint64

	// Which level of an infinite research a bar belongs to. An infinite research keeps
	// its name as it levels and its bar restarts, so without this a level-up looks like a
	// bar going backwards and the manager would put the old level's progress into the new
	// one.
	level map[string]int

	// How many times a server has been told to move onto another research without taking
	// it, so a server that cannot do it is not told once a poll for good.
	switchAttempts map[string]int

	// Custom instances are sinks: a copy is given once, and an unlock-all is asked for
	// once. Neither is a reading, and neither ever feeds the shared tree.
	copied   map[string]bool
	allGiven map[string]bool

	// The fleet's level for every level-based technology: the highest any server has
	// reported. A level is work a planet really produced, so the fleet keeps the best of
	// it and a server behind the bar is pulled up -- never the other way round. It is
	// derived from the readings on every poll, so it needs no storage of its own and a
	// manager restart re-derives it from the servers.
	levels map[string]int

	last    map[string]nodes.Research // each server's last reading, for the interface
	written map[string]string         // the last write sent to each server, so it is not repeated

	// The last level written into each server, so the same raise is not re-sent for the
	// same reading, and a server that fell behind is written again as soon as it does.
	levelsSent map[string]map[string]int
}

// researchEpsilon is how close a bar has to be to the shared one to count as equal.
// Progress is a float the game writes and reads back, so an exact comparison would
// find a difference that is only rounding.
const researchEpsilon = 0.001

var research = researchMerger{
	shared:         map[string]float64{},
	pushed:         map[string]map[string]float64{},
	known:          map[string]map[string]bool{},
	done:           map[string]bool{},
	level:          map[string]int{},
	switchAttempts: map[string]int{},
	written:        map[string]string{},
	copied:         map[string]bool{},
	allGiven:       map[string]bool{},
	levels:         map[string]int{},
	levelsSent:     map[string]map[string]int{},
}

// resetResearch forgets every reading and every pushed value. It is called when the active
// profile changes: another world's technology tree is not this world's progress.
func resetResearch() {
	research.mu.Lock()
	defer research.mu.Unlock()

	research.current = ""
	research.shared = map[string]float64{}
	research.pushed = map[string]map[string]float64{}
	research.known = map[string]map[string]bool{}
	research.done = map[string]bool{}
	research.chosenAt = 0
	research.level = map[string]int{}
	research.switchAttempts = map[string]int{}
	research.copied = map[string]bool{}
	research.allGiven = map[string]bool{}
	research.levels = map[string]int{}
	research.levelsSent = map[string]map[string]int{}
	research.last = map[string]nodes.Research{}
	research.written = map[string]string{}
	pendingSelection = nil
}

// selection is a research a server has moved onto, as the game reported it.
type selection struct {
	tech string
	tick uint64
}

// pending is the newest selection the games have reported and the manager has not
// adopted yet. Written by the event harvest, read by the merge.
var pendingSelection *selection

// noteSelection records a research a server has just moved onto.
//
// Only a change *starting* a research is a selection: a queue edit, a cancellation or a
// reversal is not a planet saying "the fleet should work on this", and the fleet's
// research must not follow one of those into nothing.
func noteSelection(tech string, tick uint64) {
	if tech == "" {
		return
	}

	research.mu.Lock()
	defer research.mu.Unlock()

	if pendingSelection == nil || tick >= pendingSelection.tick {
		pendingSelection = &selection{tech: tech, tick: tick}
	}
}

func mergeResearch(states map[string]ServerState) {
	research.mu.Lock()
	defer research.mu.Unlock()

	readings := map[string]nodes.Research{}
	order := []string{}

	for id, state := range states {
		if !state.Reachable || !state.Running || state.External {
			continue
		}

		// A custom instance is a sink: it may import the shared tree, but it never feeds it.
		// Only planets sync, whatever a custom instance's mode happens to say.
		if state.Node.Kind == "custom" ||
			(state.Node.Research != "" && state.Node.Research != "sync") {
			continue
		}

		// A node whose cache is empty has nothing to contribute and must not be read
		// as a progress of zero, which would look like a planet that reset its labs.
		cached, err := registry.State(state.Node)
		if err != nil || cached.Research == nil {
			continue
		}

		readings[id] = *cached.Research
		order = append(order, id)
	}

	research.last = readings

	if len(readings) == 0 {
		// Custom instances still need their one-off copy or unlock, even when no planet
		// has reported anything this poll.
		research.seedCustom(states)
		return
	}
	sort.Strings(order)

	// What is finished is what the servers *report* as finished, recomputed every poll
	// rather than accumulated. A technology can be reversed -- by a script, by an action,
	// by a map reset -- and a set that only ever grew would keep telling six servers about
	// something the games no longer agree on.
	done := map[string]bool{}
	for _, reading := range readings {
		for _, name := range reading.Researched {
			done[name] = true
		}
	}
	research.done = done

	research.chooseCurrent(readings, order)
	research.resetLevels(readings, order)
	research.bank(readings, order)

	// The fleet's level for each technology, before anything is pushed: this is the value
	// every server below it is pulled up to.
	research.mergeLevels(readings)

	if research.finish() {
		research.chooseCurrent(readings, order)
	}

	pushResearch(readings, order)
	pushLevels(readings, order)
	research.seedCustom(states)
}

// seedCustom gives a custom instance its one-off research: a copy of the fleet's tree, or
// everything unlocked. Both are sink-only and are asked for once per manager lifetime (and
// again after a restart), because the mod's writes are idempotent and a custom instance must
// never become a source.
func (m *researchMerger) seedCustom(states map[string]ServerState) {
	names := make([]string, 0, len(m.done))
	for name := range m.done {
		names = append(names, name)
	}
	sort.Strings(names)

	for id, state := range states {
		node := state.Node
		if node.Kind != "custom" || node.External || !state.Running {
			continue
		}

		switch node.Research {
		case "copy":
			if m.copied[id] || len(names) == 0 {
				continue
			}
			levels := map[string]int{}
			for name, level := range m.levels {
				levels[name] = level
			}
			payload := map[string]any{"researched": names}
			if len(levels) > 0 {
				payload["levels"] = levels
			}
			if err := registry.Post(node, "/research", payload, nil, nodes.WriteTimeout); err != nil {
				log.Printf("research: %s did not take the copy: %v", id, err)
				continue
			}
			m.copied[id] = true
			log.Printf("research: %s copied %d technologies at the fleet's levels", id, len(names))

		case "all":
			if m.allGiven[id] {
				continue
			}
			if err := registry.Post(node, "/call", map[string]any{"fn": "research_all"}, nil, nodes.WriteTimeout); err != nil {
				log.Printf("research: %s did not take unlock-all: %v", id, err)
				continue
			}
			m.allGiven[id] = true
			log.Printf("research: %s unlocked everything", id)
		}
	}
}

// resetResearchSeed forgets a custom instance's one-off research, so changing its mode
// applies the new mode instead of being suppressed by the old one.
func resetResearchSeed(id string) {
	research.mu.Lock()
	delete(research.copied, id)
	delete(research.allGiven, id)
	research.mu.Unlock()
}

// resetLevels starts a new bar when an infinite research levels up.
//
// The name is the same, so the only sign is the level the game reports. Without this the
// manager would see a bar fall from a full one to nothing, count no contribution from it
// -- which is right -- and then write the finished level's progress back into the new
// one, completing a level nobody produced.
func (m *researchMerger) resetLevels(readings map[string]nodes.Research, order []string) {
	for _, id := range order {
		reading := readings[id]
		if reading.Current == "" || reading.Level == 0 {
			continue
		}

		known, seen := m.level[reading.Current]
		if !seen {
			m.level[reading.Current] = reading.Level
			continue
		}
		if reading.Level == known {
			continue
		}

		log.Printf("research: %s is on level %d now, starting its bar again",
			reading.Current, reading.Level)

		m.level[reading.Current] = reading.Level
		delete(m.shared, reading.Current)

		// Every server is seeing this level for the first time, so what each of them had
		// for the last one is not a baseline to measure against.
		for server := range m.pushed {
			delete(m.pushed[server], reading.Current)
		}
	}
}

// bank adds each server's contribution to whatever *it* is researching.
//
// A contribution is what a server has added since the manager last looked at it, not
// the whole bar. That distinction is the difference between a shared bar and a
// nonsense one: the manager holds its bookkeeping in memory, so after a restart every
// server is being seen for the first time, and treating a full bar as fresh science
// would push the shared value past 100% and finish a technology nobody researched.
//
// First sight therefore takes the server's bar as the truth and contributes nothing;
// only growth after that counts. It is also what a planet joining a research already
// in progress gets, which is right for the same reason.
//
// Banked per technology rather than only against the shared one, which is what makes
// a forced switch lose nobody's work: a planet moved off a technology has already had
// its progress counted, so when the fleet gets there the bar starts where the work
// left it.
func (m *researchMerger) bank(readings map[string]nodes.Research, order []string) {
	for _, id := range order {
		reading := readings[id]
		if reading.Current == "" || m.done[reading.Current] {
			continue
		}

		if m.pushed[id] == nil {
			m.pushed[id] = map[string]float64{}
		}

		previous, seen := m.pushed[id][reading.Current]
		if !seen {
			m.pushed[id][reading.Current] = reading.Progress
			if reading.Progress > m.shared[reading.Current] {
				m.shared[reading.Current] = reading.Progress
			}
			continue
		}

		delta := reading.Progress - previous
		if delta <= 0 {
			// Either the manager wrote a higher value into this server that has not
			// landed yet, or this planet has added nothing since. Neither is a loss:
			// the work was counted when it was produced.
			continue
		}

		m.shared[reading.Current] += delta
		m.pushed[id][reading.Current] = reading.Progress
	}
}

// finish closes off the fleet's current technology when it is done, and reports
// whether anything actually closed -- a technology already recorded as done, or one
// still in progress, is not a reason to go looking for the next one.
func (m *researchMerger) finish() bool {
	if m.current == "" {
		return false
	}

	if !m.done[m.current] && m.shared[m.current] < 1 {
		return false
	}

	delete(m.shared, m.current)
	m.current = ""
	return true
}

// chooseCurrent decides which single research the fleet is on.
//
// Real Space Age has one research, so after the split somebody has to hold the single
// answer and tell everybody else. A player picking a research is a decision about the
// fleet, not about the planet they happen to be standing on, so the newest selection --
// ordered by the tick the game reported it at -- is the one everybody follows. That is
// what makes "nauvis chose X, vulcanus chose Y" end with all six on the same
// technology, and it is the same last-click-wins behaviour one force already has.
//
// With nothing newer to go on, the fleet stays on what it is on while any server still
// reports it, and otherwise falls back to the technology with the most progress behind
// it -- which is what a manager that has just started, with six planets already
// researching, has to work from.
func (m *researchMerger) chooseCurrent(readings map[string]nodes.Research, order []string) {
	if pendingSelection != nil {
		chosen := *pendingSelection
		pendingSelection = nil

		if chosen.tech != m.current && chosen.tick >= m.chosenAt {
			log.Printf("research: the fleet is on %s now, chosen at tick %d",
				chosen.tech, chosen.tick)

			m.current = chosen.tech
			m.chosenAt = chosen.tick
			m.switchAttempts = map[string]int{}
			return
		}
	}

	if m.current != "" && !m.done[m.current] {
		// Still being researched somewhere? Then it is still the fleet's research.
		for _, id := range order {
			if readings[id].Current == m.current {
				return
			}
		}

		// Nobody is on it and nobody has chosen anything: it is over, or the planets that
		// were on it are gone.
		m.current = ""
	}

	best, bestProgress := "", -1.0

	for _, id := range order {
		technology := readings[id].Current
		if technology == "" || m.done[technology] {
			continue
		}

		progress := m.shared[technology]
		if progress < readings[id].Progress {
			progress = readings[id].Progress
		}

		if progress > bestProgress || (progress == bestProgress && technology < best) || best == "" {
			best, bestProgress = technology, progress
		}
	}

	m.current = best
	if best != "" && m.shared[best] == 0 {
		// A technology nobody has banked anything for yet starts at the highest single
		// planet's progress, so the fleet does not visibly lose what one planet already had.
		m.shared[best] = bestProgress
	}
}

// pushResearch tells each server the shared tree and where the fleet's research
// stands.
//
// Three rules, each of which came out of watching this lose work or stall:
//
//   - A server is told about technologies it has not *reported* as researched, never
//     about ones this manager believes it has. What a server has is what it says it has;
//     a write the game refuses would otherwise be believed and never retried, which is
//     how a finished technology disappears.
//   - A server is pulled up to the shared bar only from *below* it. A server ahead of the
//     bar has already had its growth counted, and writing the shared value over it
//     destroys whatever it has added since the manager read it.
//   - The same correction is not repeated for the same reading, but it is re-sent as soon
//     as that reading changes -- a server that fell behind has to be pulled back up, and
//     a fixed key based only on the shared value would suppress exactly that.
func pushResearch(readings map[string]nodes.Research, order []string) {
	progress := research.shared[research.current]
	pushed := 0

	for _, id := range order {
		node, ok := registry.Get(id)
		if !ok {
			continue
		}

		if research.known[id] == nil {
			research.known[id] = map[string]bool{}
		}
		for _, name := range readings[id].Researched {
			research.known[id][name] = true
		}

		// Only the technologies this server has not reported itself: a full tree is tens
		// of kilobytes of RCON traffic, and most of it is news the server already had.
		missing := []string{}
		for name := range research.done {
			if !research.known[id][name] {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)

		onAnotherResearch := research.current != "" && readings[id].Current != research.current
		belowTheBar := research.current != "" && readings[id].Current == research.current &&
			readings[id].Progress < progress-researchEpsilon

		if !onAnotherResearch && !belowTheBar && len(missing) == 0 {
			continue
		}

		// A server that will not take the fleet's research is told a few times and then
		// left alone, because from here a refused switch and a successful one look the
		// same and the log would otherwise carry it once a poll, for good.
		const switchTries = 5
		if onAnotherResearch {
			fingerprint := id + "|" + research.current
			if research.switchAttempts[fingerprint] >= switchTries {
				continue
			}
			research.switchAttempts[fingerprint]++
		}

		// A pull up to the bar is not repeated for the same reading: it lands, the reading
		// changes and the next one is a different write. A move onto another research is
		// not suppressed, because a planet that stays where it was has to be told again --
		// and a refused switch looks identical to a successful one from here.
		if len(missing) == 0 && !onAnotherResearch {
			key := fmt.Sprintf("%s|%.4f|%s|%.4f", research.current, progress,
				readings[id].Current, readings[id].Progress)
			if research.written[id] == key {
				continue
			}
			research.written[id] = key
		}

		payload := map[string]any{"researched": missing}
		if research.current != "" {
			payload["current"] = research.current
			payload["progress"] = progress
		}

		if err := registry.Post(node, "/research", payload, nil, nodes.WriteTimeout); err != nil {
			log.Printf("research: %s did not take the shared state: %v", id, err)
			continue
		}

		// Remember what was written, so the server's next reading is measured against it
		// and not against its own previous value.
		if research.pushed[id] == nil {
			research.pushed[id] = map[string]float64{}
		}
		if research.current != "" {
			research.pushed[id][research.current] = progress
		}

		pushed++
	}

	if pushed > 0 {
		log.Printf("research: %d technologies shared, current=%q at %.0f%%, pushed to %d servers",
			len(research.done), research.current, progress*100, pushed)
	}
}

// researchView is what the interface reads.
type researchView struct {
	Current    string             `json:"current,omitempty"`
	Progress   float64            `json:"progress"`
	Researched []string           `json:"researched"`
	Planets    map[string]float64 `json:"planets,omitempty"`
	Levels     map[string]int     `json:"levels,omitempty"`
}

// mergeLevels takes the fleet's level for each technology: the highest reading wins.
//
// A level is work a planet really produced, and a split world must not discard it -- the
// same reason the progress bar sums instead of taking whichever server is furthest along.
// Only level-based technologies are reported at all, so nothing here has to know which
// ones those are. The map is recomputed every poll rather than accumulated, so a level
// that the games no longer agree on cannot linger.
func (m *researchMerger) mergeLevels(readings map[string]nodes.Research) {
	levels := map[string]int{}

	for _, reading := range readings {
		for name, level := range reading.Levels {
			if level > levels[name] {
				levels[name] = level
			}
		}
	}

	m.levels = levels
}

// pushLevels lifts every server up to the fleet's level.
//
// Three rules, each of which is why this cannot be a single full-map write:
//
//   - Only raise. A server at or above the fleet's level has already had its work counted
//     and is left alone; writing the fleet value over it would undo what it earned. The
//     mod enforces the same rule, so a race between the read and the write cannot lower it.
//   - Only what the server can take. A level write enables a technology, so a server that
//     has not unlocked it is skipped rather than forced open; the next tier pulls it in.
//   - Only what changed. What was last written into each server is remembered, so a poll
//     that reads before the write has landed does not send the same raise again forever,
//     while a server that is genuinely behind is written as soon as it reports so.
func pushLevels(readings map[string]nodes.Research, order []string) {
	if len(research.levels) == 0 {
		return
	}

	pushed := 0

	for _, id := range order {
		node, ok := registry.Get(id)
		if !ok {
			continue
		}

		wanted := map[string]int{}
		for name, level := range research.levels {
			if level <= readingLevel(readings[id], name) {
				continue
			}
			if !readingReady(readings[id], name) {
				continue
			}
			wanted[name] = level
		}

		if research.levelsSent[id] == nil {
			research.levelsSent[id] = map[string]int{}
		}
		for name, level := range wanted {
			if research.levelsSent[id][name] == level {
				delete(wanted, name)
			}
		}
		if len(wanted) == 0 {
			continue
		}

		if err := registry.Post(node, "/research", map[string]any{"levels": wanted}, nil, nodes.WriteTimeout); err != nil {
			log.Printf("research: %s did not take its levels: %v", id, err)
			continue
		}

		for name, level := range wanted {
			research.levelsSent[id][name] = level
		}
		pushed++
	}

	if pushed > 0 {
		log.Printf("research: levels pushed to %d servers (%d technologies at the fleet's level)", pushed, len(research.levels))
	}
}

// readingLevel is what one server reported for a technology, or 0.
func readingLevel(reading nodes.Research, name string) int {
	if reading.Levels == nil {
		return 0
	}
	return reading.Levels[name]
}

// readingReady says whether a server can have a level written into it.
//
// A technology that is not enabled and not researched is locked there, and a level write
// sets `enabled = true` -- so writing it would force progression the game did not ask for.
// Readiness is the mod's own answer about this server, not a guess from a level being
// present: that is what keeps a refused write from being queued again on every poll.
func readingReady(reading nodes.Research, name string) bool {
	if reading.Ready != nil {
		return reading.Ready[name]
	}
	return reading.Levels != nil && reading.Levels[name] > 0
}

func (m *researchMerger) view() researchView {
	readings := m.last

	view := researchView{
		Current:  m.current,
		Progress: m.shared[m.current],
		Planets:  map[string]float64{},
		Levels:   map[string]int{},
	}

	for name := range m.done {
		view.Researched = append(view.Researched, name)
	}
	sort.Strings(view.Researched)

	for id, reading := range readings {
		if reading.Current != "" {
			view.Planets[id] = reading.Progress
		}
	}

	for name, level := range m.levels {
		view.Levels[name] = level
	}

	return view
}

// bundle writes every server's save into one archive, named by instance id.
//
// A split world is one artefact rather than six files somebody keeps in step by
// hand, so this is the thing that can be moved, copied or restored as a unit.
func bundle(w io.Writer) error {
	gz := gzip.NewWriter(w)
	defer gz.Close()

	archive := tar.NewWriter(gz)
	defer archive.Close()

	for _, node := range registry.Hosted() {
		// The live save in the profile is the current world. This is a copy, not a save:
		// starting a game to make a backup is what the manager owns and refuses to do in a
		// read-only request.
		data, err := os.ReadFile(filepath.Join(profileSavesDir(), node.ID+".zip"))
		if err != nil {
			log.Printf("bundle: %s: %v", node.ID, err)
			continue
		}

		header := &tar.Header{
			Name:    node.ID + ".zip",
			Mode:    0o644,
			Size:    int64(len(data)),
			ModTime: time.Now(),
		}
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		if _, err := archive.Write(data); err != nil {
			return err
		}

		log.Printf("bundle: %s (%d bytes)", node.ID, len(data))
	}

	return nil
}

// restore unpacks an archive and puts each save back where its own server expects
// it. An entry naming a server that is not in the topology is skipped rather than
// guessed at.
func restore(source io.Reader) ([]string, error) {
	gz, err := gzip.NewReader(source)
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	archive := tar.NewReader(gz)
	restored := []string{}

	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return restored, err
		}

		id := strings.TrimSuffix(header.Name, ".zip")
		node, known := registry.Get(id)
		if !known {
			log.Printf("restore: %s is not in the topology, skipping", header.Name)
			continue
		}

		if err := registry.Put(node, "/saves/"+id+".zip/restore", archive, nil, nodes.WriteTimeout); err != nil {
			log.Printf("restore: %s refused it: %v", id, err)
			continue
		}

		log.Printf("restore: %s", id)
		restored = append(restored, id)
	}

	return restored, nil
}

// newestSave is this instance's live profile save. The shared saves directory means a
// directory scan would find another server's world, so the name is the instance's own.
func newestSave(node nodes.Node) (nodes.FileEntry, error) {
	path := filepath.Join(profileSavesDir(), node.ID+".zip")
	info, err := os.Stat(path)
	if err != nil {
		return nodes.FileEntry{}, err
	}
	return nodes.FileEntry{Name: filepath.Base(path), Size: info.Size(), ModTime: info.ModTime()}, nil
}
