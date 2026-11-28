package node

import (
	"encoding/json"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What the loop last saw inside the game.
//
// The manager asks each node for its research, its telemetry and the events it
// has witnessed far more often than any of those change, so nothing here is
// fetched on demand: the loop refreshes this between jobs, and every read
// endpoint answers out of memory. A manager polling six nodes reads six caches
// and never makes a game do work.

type Player struct {
	Name    string `json:"name"`
	Admin   bool   `json:"admin,omitempty"`
	Viewing bool   `json:"viewing,omitempty"`
	Surface string `json:"viewing_surface,omitempty"`
}

type Research struct {
	Instance   string   `json:"instance"`
	Researched []string `json:"researched"`
	Current    string   `json:"current,omitempty"`
	Progress   float64  `json:"progress"`
	// Level of the current research, which an infinite one advances without changing its
	// name.
	Level int    `json:"level"`
	Tick  uint64 `json:"tick"`
	// Every level-based technology this server has and the level it is at. Kept apart from
	// Researched because an infinite research is advanced, never completed, so it is not in
	// that list at all -- which is how one planet's levels used to stay on that planet.
	Levels map[string]int `json:"levels,omitempty"`
	// Which of those this server can actually have written: a technology it has not
	// unlocked is skipped rather than forced open, and knowing that here is what stops a
	// refused write being re-sent on every poll.
	Ready map[string]bool `json:"levels_ready,omitempty"`
}

type Telemetry struct {
	Tick      uint64   `json:"tick"`
	Players   []Player `json:"players"`
	UPSTarget float64  `json:"ups_target,omitempty"`
	// The players whose body this world holds -- its save has their character -- whether or not
	// they are connected. Passed through to the manager, which takes a body's home from it.
	Bodies []string `json:"bodies,omitempty"`

	// The simulation speed the mod reports: the game's own game.speed. The manager holds it
	// for the fleet and puts it back when a server comes up at 1x.
	Speed float64 `json:"speed,omitempty"`
	// What the game is actually getting, measured between two housekeeping passes.
	// UPSTarget is what it is set to reach; this is what it reaches.
	UPS float64 `json:"ups,omitempty"`
	// The Factorio process's memory, from /proc. The manager shows this per save so a
	// fleet can be sized before it is started.
	RSSMiB  float64 `json:"rss_mib,omitempty"`
	PeakMiB float64 `json:"peak_mib,omitempty"`
	// How many other servers this game's mod has been told about. A world that was just
	// created knows none of them, and this is how the manager sees that rather than having
	// to catch a restart between two polls.
	Destinations int `json:"destinations"`
	// Whether the game is held still. The fleet pauses together when one of its servers
	// stops answering, and this is how anybody can see that it did.
	Paused bool `json:"paused"`
}

// State is the whole picture one node holds about its own server.
type State struct {
	Instance string `json:"instance"`
	Running  bool   `json:"running"`
	Version  string `json:"version,omitempty"`

	// Zero when the cache has nothing to say, which is the truth while the server
	// is down or has not answered yet.
	RefreshedAt time.Time  `json:"refreshed_at,omitempty"`
	Research    *Research  `json:"research,omitempty"`
	Telemetry   *Telemetry `json:"telemetry,omitempty"`
	Events      int        `json:"events_pending"`
	LastError   string     `json:"last_error,omitempty"`

	// The fleet's platform list, as the mod last reported it. Held here rather than read
	// on request: the manager polls this every few seconds, and a live RCON round trip on
	// that path is slower than the manager's own read timeout -- which is how this came to
	// be an empty body every poll.
	Platforms json.RawMessage `json:"platforms,omitempty"`
}

type stateStore struct {
	mu    sync.RWMutex
	state State
}

func (s *stateStore) snapshot() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// sampleTelemetry fills in what the mod cannot report: what the process is costing, and how
// many ticks it is actually getting. UPS is measured between two housekeeping passes, so the
// first pass after a load reports nothing rather than a made-up number.
func (n *Node) sampleTelemetry(telemetry *Telemetry) {
	telemetry.RSSMiB, telemetry.PeakMiB = n.gameMemory()

	if !n.lastTelemetryAt.IsZero() && telemetry.Tick >= n.lastTelemetryTick {
		if seconds := time.Since(n.lastTelemetryAt).Seconds(); seconds > 0 {
			telemetry.UPS = float64(telemetry.Tick-n.lastTelemetryTick) / seconds
		}
	}
	n.lastTelemetryTick = telemetry.Tick
	n.lastTelemetryAt = time.Now()
}

// gameMemory reads the Factorio process's resident and peak memory from /proc, in MiB. The
// OS is the only place that knows it: the game reports ticks, not bytes.
func (n *Node) gameMemory() (rss, peak float64) {
	n.mu.Lock()
	cmd := n.cmd
	n.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return 0, 0
	}

	raw, err := os.ReadFile("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/status")
	if err != nil {
		return 0, 0
	}

	for _, line := range strings.Split(string(raw), "\n") {
		switch {
		case strings.HasPrefix(line, "VmRSS:"):
			rss = kilobytes(line)
		case strings.HasPrefix(line, "VmHWM:"):
			peak = kilobytes(line)
		}
	}
	return rss, peak
}

func kilobytes(line string) float64 {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	value, err := strconv.ParseFloat(fields[1], 64)
	if err != nil {
		return 0
	}
	return value / 1024
}

// housekeep is the loop's own work: one refresh of everything the game can tell
// this node, plus a drain of the mod's event queue into this node's buffer.
//
// It never runs in front of a job (see loop), and it never fails the loop: a
// server that is down or wedged is recorded as such rather than treated as an
// error, because "the game did not answer" is a state the manager needs to see.
func (n *Node) housekeep() {
	n.lastHousekeep = time.Now()

	if !n.processRunning() {
		n.state.mu.Lock()
		n.state.state.Running = false
		n.state.state.Research = nil
		n.state.state.Telemetry = nil
		n.state.state.Platforms = nil
		n.state.state.LastError = ""
		n.state.mu.Unlock()

		// A stopped server has no tree to report, so the last reading is not carried
		// across a stop either: the next start loads whatever save is there.
		n.mu.Lock()
		n.lastResearch = nil
		n.mu.Unlock()
		return
	}

	state := State{
		Instance: n.instance,
		Running:  true,
		Version:  n.installedVersion(),
	}

	// Identity first: the mod routes nobody until it knows which server it is, so
	// nothing else here is worth reading before that lands.
	n.ensureIdentified()

	research, err := n.readResearch()
	if err != nil {
		state.LastError = err.Error()
		log.Printf("[%s] housekeeping could not read research: %v", n.instance, err)
		// A transient timeout is not an empty tree. Reporting nil here wiped the cache,
		// so one failed UDP round trip made the whole fleet's research view flicker to
		// zero and made the manager skip this server on that poll.
		state.Research = n.cachedResearch()
	} else {
		research.Instance = n.instance
		// The level read is its own pass, so a tree that read cleanly can still carry no
		// levels; the last map that was read is better than none.
		if research.Levels == nil {
			research.Levels = n.cachedLevels()
		}
		state.Research = &research
		n.rememberResearch(&research)
	}

	// Telemetry, platforms and events come back over RCON. The mod's data paths are RCON
	// (calls into the game) and localhost UDP (pushes from the game); nothing is scraped
	// from stdout.
	telemetry, err := n.readTelemetry()
	if err != nil {
		state.LastError = err.Error()
		log.Printf("[%s] housekeeping could not read telemetry: %v", n.instance, err)
	} else {
		n.sampleTelemetry(&telemetry)
		state.Telemetry = &telemetry
	}

	platforms, err := n.readPlatforms()
	if err != nil {
		log.Printf("[%s] housekeeping could not read platforms: %v", n.instance, err)
	} else {
		state.Platforms = platforms
	}

	n.drainIntoEvents()

	n.state.mu.Lock()
	n.state.state = state
	n.state.state.RefreshedAt = time.Now()
	n.state.state.Events = n.eventCount()
	n.state.mu.Unlock()
}

// readResearch pages through the mod's technology list.
//
// The whole tree is one page away from being too big for a single RCON frame --
// the companion mod this stack replaced had to chunk its reports at 4096 bytes --
// and the list only grows as the save progresses, so the node asks for it in
// pages and assembles them here rather than depending on one oversized reply
// surviving the trip.
func (n *Node) readResearch() (Research, error) {
	research, err := readResearchPages(n.modCall)
	if err != nil {
		return research, err
	}

	levels, ready, levelErr := n.readResearchLevels()
	if levelErr != nil {
		// The technology list and the level list are two reads; one failing must not
		// discard the other, which is why the level map is reported separately.
		log.Printf("[%s] housekeeping could not read research levels: %v", n.instance, levelErr)
		return research, nil
	}
	research.Levels = levels
	research.Ready = ready

	return research, nil
}

// readResearchLevels reads every level-based technology, a page at a time.
//
// The levels are a separate read because the technology list only carries what is
// *researched*: an infinite research is advanced rather than finished, so it is not in
// that list and its level was never reported anywhere. Pages are the same size as the
// technology list for the same reason -- a hundred names with their levels is more than
// one RCON frame carries.
func (n *Node) readResearchLevels() (map[string]int, map[string]bool, error) {
	return readResearchLevelPages(n.modCall)
}

// readResearchLevelPages is the paging itself, with the mod call passed in so it can be
// exercised without a running game.
func readResearchLevelPages(call func(string, ...any) (string, error)) (map[string]int, map[string]bool, error) {
	const page = 64

	levels := map[string]int{}
	ready := map[string]bool{}
	offset := 0

	for {
		raw, err := call("research_levels", map[string]any{"offset": offset, "limit": page})
		if err != nil {
			return levels, ready, err
		}

		var chunk struct {
			Items json.RawMessage `json:"items"`
			Count int             `json:"count"`
			Total int             `json:"total"`
		}
		if err := decodeFirst(raw, &chunk); err != nil {
			return levels, ready, err
		}

		entries, err := decodeLevels(chunk.Items)
		if err != nil {
			return levels, ready, err
		}
		for name, entry := range entries {
			levels[name] = entry.Level
			ready[name] = entry.Ready
		}

		// An empty page is the end even when the count disagrees, for the same reason the
		// technology list trusts the page: a mismatch must not loop forever.
		if chunk.Total == 0 || offset+chunk.Count >= chunk.Total || len(entries) == 0 {
			break
		}
		offset += chunk.Count
	}

	return levels, ready, nil
}

// levelEntry is one technology in a level page.
type levelEntry struct {
	Level int
	Ready bool
}

// decodeLevels accepts either shape the game can produce, like decodeList: an empty page
// arrives as {} and a populated one as an array of entries.
func decodeLevels(raw json.RawMessage) (map[string]levelEntry, error) {
	if len(raw) == 0 {
		return nil, nil
	}

	type wire struct {
		Name  string `json:"name"`
		Level int    `json:"level"`
		Ready bool   `json:"ready"`
	}

	collect := func(items []wire) map[string]levelEntry {
		out := make(map[string]levelEntry, len(items))
		for _, entry := range items {
			if entry.Name != "" {
				out[entry.Name] = levelEntry{Level: entry.Level, Ready: entry.Ready}
			}
		}
		return out
	}

	var list []wire
	if err := json.Unmarshal(raw, &list); err == nil {
		return collect(list), nil
	}

	var keyed map[string]wire
	if err := json.Unmarshal(raw, &keyed); err != nil {
		return nil, err
	}
	items := make([]wire, 0, len(keyed))
	for _, entry := range keyed {
		items = append(items, entry)
	}
	return collect(items), nil
}

// rememberResearch keeps the last reading that actually succeeded.
func (n *Node) rememberResearch(research *Research) {
	n.mu.Lock()
	n.lastResearch = research
	n.mu.Unlock()
}

// cachedResearch is what the node still knows when a read fails.
func (n *Node) cachedResearch() *Research {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.lastResearch
}

// cachedLevels is the last level map that was read successfully, so a failed read in the
// same window leaves the levels a server already reported intact.
func (n *Node) cachedLevels() map[string]int {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.lastResearch == nil {
		return nil
	}
	return n.lastResearch.Levels
}

// readResearchPages is the paging itself, with the mod call passed in so it can be
// exercised without a running game.
func readResearchPages(call func(string, ...any) (string, error)) (Research, error) {
	const page = 64

	research := Research{}
	offset := 0

	for {
		raw, err := call("research_state", map[string]any{"offset": offset, "limit": page})
		if err != nil {
			return research, err
		}

		var chunk struct {
			Items    json.RawMessage `json:"items"`
			Count    int             `json:"count"`
			Total    int             `json:"total"`
			Current  string          `json:"current"`
			Progress float64         `json:"progress"`
			Level    int             `json:"level"`
			Tick     uint64          `json:"tick"`
		}
		if err := decodeFirst(raw, &chunk); err != nil {
			return research, err
		}

		names, err := decodeList(chunk.Items)
		if err != nil {
			return research, err
		}

		research.Researched = append(research.Researched, names...)
		research.Current = chunk.Current
		research.Progress = chunk.Progress
		research.Level = chunk.Level
		research.Tick = chunk.Tick

		// A page that came back empty is the end even when the count disagrees:
		// trusting the empty page is what stops a mismatch from looping forever.
		if chunk.Total == 0 || offset+chunk.Count >= chunk.Total || len(names) == 0 {
			break
		}
		offset += chunk.Count
	}

	return research, nil
}

func (n *Node) readTelemetry() (Telemetry, error) {
	raw, err := n.modCall("report")
	if err != nil {
		return Telemetry{}, err
	}
	return parseReport([]byte(raw))
}

func parseReport(raw []byte) (Telemetry, error) {
	var report struct {
		Tick         uint64          `json:"tick"`
		UPSTarget    float64         `json:"ups_target"`
		Destinations int             `json:"destinations"`
		Paused       bool            `json:"paused"`
		Players      json.RawMessage `json:"players"`
	}
	if err := decodeFirst(string(raw), &report); err != nil {
		return Telemetry{}, err
	}

	players, err := decodePlayers(report.Players)
	if err != nil {
		return Telemetry{}, err
	}

	return Telemetry{
		Tick: report.Tick, Players: players,
		UPSTarget: report.UPSTarget, Destinations: report.Destinations,
		Paused: report.Paused,
	}, nil
}

// decodePlayers accepts either shape, for the same reason decodeList does: with
// nobody connected, table_to_json renders the player list as {} rather than [], and
// a decoder that knows only the array turns "no players" into a failed poll.
func decodePlayers(raw json.RawMessage) ([]Player, error) {
	if len(raw) == 0 {
		return nil, nil
	}

	var list []Player
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}

	var keyed map[string]Player
	if err := json.Unmarshal(raw, &keyed); err == nil {
		out := make([]Player, 0, len(keyed))
		for _, player := range keyed {
			out = append(out, player)
		}
		return out, nil
	}

	return nil, nil
}

// ensureIdentified pushes this server's identity to the mod, once. Must be called
// from the loop.
//
// It lives on the idle pass rather than in start() on purpose: the game takes
// seconds to open its RCON port, and a start that waited for it would hold the
// queue -- blocking every other request -- for as long as the game felt like
// taking. Retrying from the loop costs nothing and cannot be forgotten by a
// caller.
func (n *Node) ensureIdentified() {
	if n.isIdentified() {
		return
	}

	if _, err := n.setInstanceOnMod(); err != nil {
		return
	}

	n.mu.Lock()
	n.identified = true
	n.mu.Unlock()

	log.Printf("[%s] mod knows its instance", n.instance)
}

func (n *Node) isIdentified() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.identified
}

// expireCache asks the loop to refresh now, rather than clearing what it holds.
//
// Blanking the cache looked tidy and was wrong: the manager polls every few seconds,
// and a cache emptied on every push meant a page that read it would often find
// nothing at all. Waiting for the next scheduled pass was also wrong, just less
// loudly: a read taken straight after a write answered with the value being replaced,
// which is how a push looks like it did nothing. So the loop is nudged, and it
// refreshes as soon as the queue is empty -- which is exactly the idle work it exists
// for.
func (n *Node) expireCache() {
	n.mu.Lock()
	n.lastHousekeep = time.Time{}
	n.mu.Unlock()

	select {
	case n.wake <- struct{}{}:
	default:
	}
}

// decodeList accepts either shape the game can produce.
//
// helpers.table_to_json cannot tell an empty array from an empty table, so an
// empty list arrives as {} and a populated one as []; a decoder that knows only
// one of those silently loses a whole technology list.
func decodeList(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}

	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}

	var keyed map[string]string
	if err := json.Unmarshal(raw, &keyed); err == nil {
		out := make([]string, 0, len(keyed))
		for _, name := range keyed {
			out = append(out, name)
		}
		return out, nil
	}

	return nil, nil
}

// readPlatforms is what this server's platforms are, straight from the mod.
//
// The reply is the node's own envelope with the mod's JSON inside it, so the envelope
// comes off here and what is cached is the mod's answer.
func (n *Node) readPlatforms() (json.RawMessage, error) {
	raw, err := n.modCall("platforms")
	if err != nil {
		return nil, err
	}

	var envelope struct {
		Output string `json:"output"`
	}
	if err := decodeFirst(raw, &envelope); err == nil && envelope.Output != "" {
		raw = envelope.Output
	}

	return json.RawMessage(raw), nil
}
