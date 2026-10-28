package api

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// The fleet as one thing.
//
// The split world is one world: a save is six files and a set of facts about them, the
// controls act on all six at once, and the settings are one copy. Nothing here is about a
// single server, which is why none of it takes a server id.

// FleetSave is one saved world: the six saves and the facts that make them a fleet.
type FleetSave struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
	Servers   []string  `json:"servers,omitempty"`
	// What the whole fleet is expected to hold when this save is loaded, in MiB. Zero when
	// the archive predates the measurement, which is the truth rather than a guess.
	TotalExpectedRAMMiB float64 `json:"total_expected_ram_mib,omitempty"`
}

// fleetFacts travels inside the archive. A save is not only six zip files: the manager's
// own knowledge -- where each player's body was -- is part of the world, and without it a
// player loads as a stranger on a planet that is not theirs.
type fleetFacts struct {
	CreatedAt time.Time `json:"created_at"`
	// The whole structure the save belongs to: the core fleet and every custom instance,
	// with each instance's surfaces and the build it ran. This is what the interface compares
	// the current fleet against, and what "use the settings on the save" restores.
	Topology        []nodes.Node      `json:"topology"`
	FactorioVersion string            `json:"factorio_version,omitempty"`
	Bodies          map[string]string `json:"bodies"`
	Mods            []FleetMod        `json:"mods"`
	Versions        map[string]string `json:"versions"`
	ServerSettings  json.RawMessage   `json:"server_settings,omitempty"`
	GameSettings    []byte            `json:"game_settings,omitempty"`
	// What each world was running at. A world is saved with the speed it was played at,
	// and a load puts that back instead of resetting every server to 1x.
	Speeds map[string]float64 `json:"speeds,omitempty"`
	// Which archive entry is which world. The entry names are ids, but a save should say
	// what it holds rather than leave somebody to infer it from a file name.
	Worlds []fleetWorld `json:"worlds,omitempty"`
}

// storedSpeedsFor is the manager's per-server speeds, limited to the servers in an archive.
func storedSpeedsFor(servers []nodes.Node) map[string]float64 {
	out := map[string]float64{}
	stored := loadStoredSpeeds()
	for _, node := range servers {
		if speed, known := stored[node.ID]; known {
			out[node.ID] = speed
		}
	}
	return out
}

// fleetWorld maps one entry in the archive to the instance it is restored to.
type fleetWorld struct {
	Entry    string   `json:"entry"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Surfaces []string `json:"surfaces,omitempty"`
	// The file the game itself wrote for this world, and the tick it held when it did.
	// The entry is the id so a load has a stable target; this says what it actually is.
	Save string `json:"save,omitempty"`
	Tick uint64 `json:"tick,omitempty"`
}

// fleetSaveMeta is what the game told us about the save it wrote.
type fleetSaveMeta struct {
	file string
	tick uint64
}

func settingsSnapshot() (json.RawMessage, []byte) {
	var server json.RawMessage
	if len(canonical.Server) > 0 {
		server = append(json.RawMessage(nil), canonical.Server...)
	}
	return server, append([]byte(nil), canonical.Game...)
}

func surfaceIDs(node nodes.Node) []string {
	ids := []string{}
	for _, surface := range node.Surfaces {
		if surface.ID != "" {
			ids = append(ids, surface.ID)
		}
	}
	return ids
}

// worldsFor says what each entry in an archive is. written limits it to the entries that made
// it into the file; nil means every server named.
func worldsFor(servers []nodes.Node, written map[string]bool) []fleetWorld {
	out := []fleetWorld{}
	for _, node := range servers {
		if written != nil && !written[node.ID] {
			continue
		}
		out = append(out, fleetWorld{
			Entry: node.ID + ".zip", ID: node.ID, Name: node.Name, Kind: node.Kind,
			Surfaces: surfaceIDs(node),
		})
	}
	return out
}

// fleetMetadata travels inside a converted archive: what each planet's save costs to load
// and how fast it runs. Written at conversion time, read when somebody picks a save.
type fleetMetadata struct {
	CreatedAt           time.Time                 `json:"created_at"`
	Planets             map[string]map[string]any `json:"planets"`
	TotalExpectedRAMMiB float64                   `json:"total_expected_ram_mib"`
	// The speeds the servers were running at when the archive was written. They belong to the
	// world rather than to the session that set them, so loading it puts them back.
	Speeds map[string]float64 `json:"speeds,omitempty"`
}

// readFleetMetadata pulls metadata.json out of an opened archive, or nil when it is not a
// converted save.
func readFleetMetadata(files []*zip.File) *fleetMetadata {
	for _, file := range files {
		if file.Name != "metadata.json" {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			return nil
		}
		defer reader.Close()

		var metadata fleetMetadata
		if err := json.NewDecoder(reader).Decode(&metadata); err != nil {
			return nil
		}
		return &metadata
	}
	return nil
}

func fleetSaveTotalRAM(path string) float64 {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return 0
	}
	defer archive.Close()

	if metadata := readFleetMetadata(archive.File); metadata != nil {
		return metadata.TotalExpectedRAMMiB
	}
	return 0
}

// hostRAMMiB is what the machine has to give the fleet, less a margin: the six servers, the
// manager and the kernel all live in it, and an OOM kill takes the whole stack with it.
func hostRAMMiB() float64 {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0
		}
		kb, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return 0
		}
		return kb / 1024 * 0.85
	}
	return 0
}

// loadedArchive is the archive the nodes are holding and what it is expected to cost.
func loadedArchive() (string, float64) {
	raw, err := os.ReadFile(filepath.Join(statePath("loaded")))
	if err != nil {
		return "", 0
	}
	name := strings.TrimSpace(string(raw))
	return name, fleetSaveTotalRAM(filepath.Join(fleetSavesDir(), name+".zip"))
}

func fleetSavesDir() string {
	dir := filepath.Join(statePath("saves"))
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// fleetAction runs one call against every server that is there, and reports what each
// said. A server that does not answer is recorded rather than aborting the rest: the
// fleet's own state is then "partly done", which is what the board is for.
func fleetAction(path string, payload any, timeout time.Duration, onlyRunning bool) map[string]string {
	out := map[string]string{}

	for _, node := range registry.List() {
		if node.External {
			out[node.ID] = "external"
			continue
		}
		if onlyRunning && !isRunning(node.ID) {
			out[node.ID] = "not running"
			continue
		}
		if !isReachable(node.ID) {
			out[node.ID] = "unreachable"
			continue
		}

		body := payload
		if path == "/start" {
			// A start is always on the build the fleet is on, not on whatever the node last
			// installed. The node fetches it if it does not have it.
			fields, ok := payload.(map[string]string)
			if ok {
				withVersion := map[string]string{}
				for key, value := range fields {
					withVersion[key] = value
				}
				version := node.Version
				if version == "" {
					version = currentFleetVersion()
				}
				if version != "" {
					withVersion["version"] = version
				}
				body = withVersion
			}
		}

		if err := registry.Post(node, path, body, nil, timeout); err != nil {
			out[node.ID] = err.Error()
			continue
		}
		markExpected(node.ID, path)
		out[node.ID] = "ok"
	}

	return out
}

// FleetStartHandler brings the whole world up.
func FleetStartHandler(w http.ResponseWriter, r *http.Request) {
	// The whole fleet only starts if the planet saves it is holding are expected to fit. Six
	// servers each holding a planet is more than this host has, and starting them anyway is
	// an OOM kill rather than a fleet.
	if name, need := loadedArchive(); need > 0 {
		if budget := hostRAMMiB(); budget > 0 && need > budget {
			fail(w, http.StatusConflict,
				"%s is expected to need about %.0f MiB across the fleet and this host has about %.0f MiB to give; start the servers you want one at a time",
				name, need, budget)
			return
		}
	}

	// Every server is given the fleet's set before any of them opens a game.
	pushFleetMods()

	fleetOperation()
	// Seven servers boot one after another and the last is not running for tens of seconds.
	// The fixed 90-second window lapsed mid-start once and the watchdog killed the fleet
	// while vulcanus was still opening -- then restarted only vulcanus. Cover the boot.
	holdWatchdogFor(10 * time.Minute)

	// The space server is the source of truth for platforms, cargo and requests. Start it
	// first and wait for its platform meta to arrive, then open the planets: a planet that
	// boots before space has nothing to pull and its copy is wrong until the next push.
	results := map[string]string{}
	space, hasSpace := spaceInstance()
	if hasSpace {
		results[space.ID] = startFleetOne(space, nil)
		if results[space.ID] == "ok" {
			waitForRunning(space, 20)
			waitForPlatformStore(space.ID, 15)
		}
	}
	for _, node := range registry.List() {
		if hasSpace && node.ID == space.ID {
			continue
		}
		results[node.ID] = startFleetOne(node, nil)
	}

	// Whatever speed each server is kept at goes back on as it comes up: nothing the game reads
	// holds it, so a boot is 1x until this says otherwise.
	enforceStoredSpeeds()

	// The world is open again: what is on disk is what is in play, so the interface's clock starts
	// from here rather than from whenever the last save before the shutdown happened.
	noteSessionStart()

	// A start with an empty registry has nothing to wait for. Indexing it inside a goroutine
	// would be a panic, and a panic outside an HTTP handler takes the whole manager down.
	if list := registry.Hosted(); len(list) > 0 {
		safeGo("the fleet start follow-up", func() {
			for _, node := range list {
				waitForRunning(node, 10)
			}
			// The saves a start opens were taken with the fleet paused, so the pause is in
			// them. Clear it before anything else: a paused world shows 60 UPS and plays
			// nothing, and the speed control cannot tell the difference.
			unpauseFleet()
			pushTopology()
			pushFleetMods()
			normaliseSettings()
			// The one sweep: every server is up, so pause the fleet, read each connector on
			// both sides, apply the canonical state and compare the weights, then resume.
			// After this the mirror is event-driven; there is no periodic platform push.
			reconcileConnectors()
			// A start is a new session. Take the save now so the game's "time since last
			// saved" begins at zero instead of at the last shutdown.
			if _, err := saveWorld(""); err != nil {
				log.Printf("start: the opening save failed: %v", err)
			}
		})
	}

	WriteResponse(w, results)
}

// FleetStopHandler saves and stops every server.
//
// Save-and-stop rather than stop: five servers stopping while the sixth has not saved is
// the split world's version of losing a session's work.
// startFleetOne starts one node on the fleet build. It is the per-node half of
// fleetAction, with the space-first ordering applied by FleetStartHandler.
func startFleetOne(node nodes.Node, extra map[string]string) string {
	if node.External {
		return "external"
	}
	if !isReachable(node.ID) {
		return "unreachable"
	}
	body := map[string]string{}
	for key, value := range extra {
		body[key] = value
	}
	version := node.Version
	if version == "" {
		version = currentFleetVersion()
	}
	if version != "" {
		body["version"] = version
	}
	if err := registry.Post(node, "/start", body, nil, nodes.LifecycleTimeout); err != nil {
		return err.Error()
	}
	markExpected(node.ID, "/start")
	return "ok"
}

func FleetStopHandler(w http.ResponseWriter, r *http.Request) {
	fleetOperation()
	WriteResponse(w, fleetAction("/stop", map[string]string{}, nodes.LifecycleTimeout, true))
}

// FleetKillHandler stops every server *without* saving.
//
// It exists because the alternative is worse: saving five planets while the sixth is
// missing is a world that has moved on without one of its parts, and no rollback undoes
// that. Losing the ticks since the last save is a very long rollback, which is the lesser
// thing.
// waitForPlatformStore waits until this instance has sent at least one platform meta.
// Used only for the space server at boot: the planets' copies should not be opened into
// an empty source.
func waitForPlatformStore(instance string, attempts int) {
	for i := 0; i < attempts; i++ {
		platformState.mu.RLock()
		updated := platformState.updated[instance]
		platformState.mu.RUnlock()
		if !updated.IsZero() {
			return
		}
		time.Sleep(time.Second)
	}
}

func FleetKillHandler(w http.ResponseWriter, r *http.Request) {
	fleetOperation()
	WriteResponse(w, fleetAction("/kill", map[string]string{}, nodes.WriteTimeout, true))
}

// unpauseFleet clears the script pause on every running server. Used after anything that
// opened a save: a save taken while paused contains the pause, so every start would otherwise
// come up frozen.
func unpauseFleet() {
	out := fleetAction("/pause", map[string]bool{"paused": false}, nodes.WriteTimeout, true)
	log.Printf("pause: cleared on %v", out)
}

func FleetPauseHandler(w http.ResponseWriter, r *http.Request) {
	fleetOperation()
	var body struct {
		Paused bool `json:"paused"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}

	WriteResponse(w, fleetAction("/pause", map[string]bool{"paused": body.Paused}, nodes.WriteTimeout, true))
}

// TakeFleetSaveHandler saves every server and writes the six saves into one archive.
//
// The servers are asked to write their save first, one after another, so what is in the
// archive is the world as it is now rather than as it was at each server's last autosave.
func TakeFleetSaveHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	_ = decodeBody(r, &body)

	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = time.Now().UTC().Format("2006-01-02_150405")
	}
	name = strings.TrimSuffix(filepath.Base(name), ".zip")

	if err := takeFleetSave(name); err != nil {
		fail(w, http.StatusBadGateway, "%s", err)
		return
	}

	WriteResponse(w, map[string]string{"saved": name})
}

func takeFleetSave(name string) error {
	servers := registry.Hosted()
	started := time.Now()

	// Every server writes its save before anything is copied, so the archive is one
	// moment of the world rather than six moments an interval apart.
	saved := map[string]bool{}
	named := map[string]fleetSaveMeta{}
	for _, node := range servers {
		if !isRunning(node.ID) {
			continue
		}

		// Ask the server for a save with a name we chose. The game writes that file itself,
		// so the archive can record exactly which file belongs to which world instead of
		// taking whatever the current save happens to be called.
		saveName := fmt.Sprintf("%s_%s", node.ID, time.Now().UTC().Format("20060102_150405"))
		answer, err := callMod(node, "save", map[string]any{"name": saveName})
		if err == nil {
			var reply struct {
				OK   bool   `json:"ok"`
				Name string `json:"name"`
				Tick uint64 `json:"tick"`
			}
			if json.NewDecoder(strings.NewReader(string(answer))).Decode(&reply) == nil && reply.OK {
				named[node.ID] = fleetSaveMeta{file: reply.Name + ".zip", tick: reply.Tick}
				saved[node.ID] = true
				continue
			}
		}

		// Older mod builds have no save call. Fall back to the console save.
		if err := registry.Post(node, "/save", map[string]string{}, nil, nodes.WriteTimeout); err != nil {
			log.Printf("fleet save: %s did not write its save: %v", node.ID, err)
			continue
		}
		saved[node.ID] = true
	}

	// And waited for, not assumed: what is read into the archive has to be a file newer than the
	// moment the save was asked for, or one planet goes into the archive in the past.
	waitForSaves(started, servers)

	path := filepath.Join(fleetSavesDir(), name+".zip")
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()

	archive := zip.NewWriter(file)
	written := map[string]bool{}
	facts := fleetFacts{
		CreatedAt:       time.Now().UTC(),
		Topology:        servers,
		FactorioVersion: currentFleetVersion(),
		Bodies:          bodySnapshot(),
		Mods:            loadModSet().Mods,
		Versions:        map[string]string{},
	}
	facts.ServerSettings, facts.GameSettings = settingsSnapshot()
	facts.Speeds = storedSpeedsFor(servers)

	for _, node := range servers {
		saveFile := ""
		if meta, ok := named[node.ID]; ok {
			saveFile = meta.file
		}
		if saveFile == "" {
			entry, err := newestSave(node)
			if err != nil {
				log.Printf("fleet save: %s has no save to take: %v", node.ID, err)
				continue
			}
			saveFile = entry.Name
		}

		response, err := registry.Stream(node, "/saves/"+saveFile, nodes.WriteTimeout)
		if err != nil && named[node.ID].file != "" {
			// game.server_save returns before a big world has finished writing (nauvis is
			// 127 MB and runs at 30 UPS); the first read was "no such file". Wait for it.
			for attempt := 0; attempt < 120; attempt++ {
				time.Sleep(time.Second)
				response, err = registry.Stream(node, "/saves/"+saveFile, nodes.WriteTimeout)
				if err == nil {
					break
				}
			}
		}
		if err != nil {
			log.Printf("fleet save: %s unreachable: %v", node.ID, err)
			continue
		}

		header := &zip.FileHeader{Name: node.ID + ".zip", Method: zip.Deflate, Modified: time.Now()}
		writer, err := archive.CreateHeader(header)
		if err != nil {
			response.Body.Close()
			return err
		}

		copied, err := io.Copy(writer, response.Body)
		response.Body.Close()
		if err != nil {
			return err
		}
		written[node.ID] = true

		if health, err := registry.Health(node); err == nil {
			facts.Versions[node.ID] = health.Version
		}
		log.Printf("fleet save: %s (%d bytes, save %s, wrote its own: %v)", node.ID, copied, saveFile, saved[node.ID])
	}

	// What the archive is, now that the entries are known.
	facts.Worlds = worldsFor(servers, written)
	for i := range facts.Worlds {
		if meta, ok := named[facts.Worlds[i].ID]; ok {
			facts.Worlds[i].Save = meta.file
			facts.Worlds[i].Tick = meta.tick
		}
	}

	entry, err := archive.Create("fleet.json")
	if err != nil {
		archive.Close()
		return err
	}
	encoded, err := json.MarshalIndent(facts, "", "  ")
	if err != nil {
		archive.Close()
		return err
	}
	if _, err := entry.Write(encoded); err != nil {
		archive.Close()
		return err
	}

	if err := archive.Close(); err != nil {
		return err
	}

	log.Printf("fleet save: wrote %s", path)
	return nil
}

func bodySnapshot() map[string]string {
	ensureBodies()
	bodyMu.RLock()
	defer bodyMu.RUnlock()

	out := map[string]string{}
	for player, server := range body {
		if server != "" {
			out[player] = server
		}
	}
	return out
}

// FleetSavesHandler lists the saves this fleet has.
func FleetSavesHandler(w http.ResponseWriter, r *http.Request) {
	entries, err := os.ReadDir(fleetSavesDir())
	if err != nil {
		WriteResponse(w, []FleetSave{})
		return
	}

	out := []FleetSave{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".zip") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, FleetSave{
			Name:                strings.TrimSuffix(entry.Name(), ".zip"),
			Size:                info.Size(),
			CreatedAt:           info.ModTime().UTC(),
			TotalExpectedRAMMiB: fleetSaveTotalRAM(filepath.Join(fleetSavesDir(), entry.Name())),
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	WriteResponse(w, out)
}

func FleetSaveDownloadHandler(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(filepath.Base(muxVar(r, "save")), ".zip")
	path := filepath.Join(fleetSavesDir(), name+".zip")

	if _, err := os.Stat(path); err != nil {
		fail(w, http.StatusNotFound, "no save called %q", name)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name+".zip"))
	http.ServeFile(w, r, path)
}

func FleetSaveDeleteHandler(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(filepath.Base(muxVar(r, "save")), ".zip")
	if err := os.Remove(filepath.Join(fleetSavesDir(), name+".zip")); err != nil {
		fail(w, http.StatusNotFound, "%s", err)
		return
	}
	WriteResponse(w, map[string]string{"removed": name})
}

// LoadFleetSaveHandler puts a saved world back on every server and starts it.
//
// A restore is the whole world, so each save goes back to the server that owns it and the
// facts inside the archive -- where each body was -- go back to the manager, which is the
// only thing that knows them.
func LoadFleetSaveHandler(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(filepath.Base(muxVar(r, "save")), ".zip")
	path := filepath.Join(fleetSavesDir(), name+".zip")

	archive, err := zip.OpenReader(path)
	if err != nil {
		fail(w, http.StatusNotFound, "no save called %q: %s", name, err)
		return
	}
	defer archive.Close()

	// Whatever is running is stopped first, and stopped *without* saving: a server holds
	// its world in memory and writes it back when it stops, so a saving stop would put the
	// world being replaced straight back over the one being loaded.
	fleetOperation()
	// A load kills, waits, restores and starts; that is minutes, not the 90-second window.
	// The watchdog killed the fleet halfway through this once, while one server was still
	// opening.
	holdWatchdogFor(10 * time.Minute)
	for _, node := range registry.Hosted() {
		if health, err := registry.Health(node); err != nil || !health.Running {
			continue
		}
		if err := registry.Post(node, "/kill", map[string]string{}, nil, nodes.WriteTimeout); err != nil {
			log.Printf("load: %s would not stop: %v", node.ID, err)
		}
	}

	// And waited for, because a file being written while the game is still shutting down
	// is a file that gets written over.
	for _, node := range registry.Hosted() {
		for i := 0; i < 30; i++ {
			if health, err := registry.Health(node); err != nil || !health.Running {
				break
			}
			time.Sleep(time.Second)
		}
	}

	restored := []string{}

	for _, entry := range archive.File {
		if entry.Name == "fleet.json" {
			continue
		}

		id := strings.TrimSuffix(filepath.Base(entry.Name), ".zip")
		node, known := registry.Get(id)
		if !known {
			log.Printf("load: %s is not in the topology, skipping", entry.Name)
			continue
		}

		save, err := entry.Open()
		if err != nil {
			log.Printf("load: %s unreadable: %v", id, err)
			continue
		}

		err = registry.Put(node, "/saves/"+id+".zip/restore", save, nil, nodes.WriteTimeout)
		save.Close()
		if err != nil {
			log.Printf("load: %s refused its save: %v", id, err)
			continue
		}

		restored = append(restored, id)
		log.Printf("load: %s", id)
	}

	// The bodies come back from the archive, because the manager is what knows them and
	// they are not in any of the saves.
	facts := readFleetFacts(archive.File)
	if facts != nil {
		ensureBodies()
		// An archive written before bodies were recorded, or a conversion that had no live
		// body map, says nothing about where anybody is. Keep what the fleet knows rather
		// than clearing it and making every player an observer.
		if len(facts.Bodies) > 0 {
			bodyMu.Lock()
			body = map[string]string{}
			for player, server := range facts.Bodies {
				if server != "" {
					body[player] = server
				}
			}
			bodyMu.Unlock()
			saveBodies()
		}

		// The world's speeds, stored beside its structure, come back with it.
		if err := adoptStoredSpeeds(facts.Speeds); err != nil {
			log.Printf("load: the archive's speeds were not taken: %v", err)
		}
	}

	// And so do the speeds: the archive's metadata is where they stood when it was taken.
	if metadata := readFleetMetadata(archive.File); metadata != nil {
		if err := adoptStoredSpeeds(metadata.Speeds); err != nil {
			log.Printf("load: the archive's speeds were not taken: %v", err)
		}
	}

	_ = os.WriteFile(filepath.Join(statePath("loaded")), []byte(name), 0o644)

	// A restored world opens with the fleet's set, not with whatever each node last had.
	pushFleetMods()

	// Started here rather than left to the caller: a world that has been restored but not
	// started is a world nobody can join -- unless it cannot fit, in which case starting all
	// six is the thing that takes the host down rather than the thing that serves anybody.
	started := map[string]string{}
	opened := map[string]string{}
	if need := fleetSaveTotalRAM(path); need > 0 && need > hostRAMMiB() {
		log.Printf("load: %s is expected to need about %.0f MiB; leaving the fleet stopped", name, need)
	} else {
		// Started by name, not "load latest".
		//
		// Each server has just been handed the save this archive holds for it. Asking for
		// "latest" instead means any other world on that node which happens to be newer --
		// a blank one made by an accidental start, an old autosave -- is opened in its place,
		// which is how loading a real world put somebody on a new one with the crash site
		// still running.
		//
		// And it is all six or nothing: the point of the archive is that every server's save
		// was written at the same moment, so loading it is one world going back, not six
		// separate choices. Loading the latest save on each server instead is what the start
		// control does, with no archive involved.
		noteSessionStart()

		for _, id := range restored {
			node, known := registry.Get(id)
			if !known {
				continue
			}

			version := node.Version
			if version == "" {
				version = currentFleetVersion()
			}
			startPayload := map[string]string{"save": id + ".zip"}
			if version != "" {
				startPayload["version"] = version
			}
			// The same pause is in every archive save. Clearing it after the starts (below)
			// covers the whole fleet in one call.

			if err := registry.Post(node, "/start", startPayload, nil, nodes.LifecycleTimeout); err != nil {
				started[id] = err.Error()
				continue
			}

			started[id] = "ok"
			opened[id] = id + ".zip"
			log.Printf("load: %s starts on %s", id, opened[id])

			// The world's speeds go back on with it.
			safeGo("a stored speed", func() { enforceStoredSpeed(id) })
		}
	}

	if len(restored) > 0 {
		safeGo("the load follow-up", func() {
			// The archive's saves were taken paused. Without this the loaded world runs no
			// ticks and every player sees a frozen map at 60 UPS.
			unpauseFleet()
			// A load is a fleet start in everything but name. The connector reconcile, the
			// topology and the settings all have to run here too; the start route did this
			// and the load route did not, so a loaded world was left without the one sweep
			// that puts the two sides of every connector back together.
			pushTopology()
			pushFleetMods()
			normaliseSettings()
			reconcileConnectors()
			if _, err := saveWorld(""); err != nil {
				log.Printf("load: the opening save failed: %v", err)
			}
		})
	}

	WriteResponse(w, map[string]any{
		"restored": restored, "started": started, "opened": opened, "bodies": len(body),
	})
}

func readFleetFacts(entries []*zip.File) *fleetFacts {
	for _, entry := range entries {
		if entry.Name != "fleet.json" {
			continue
		}

		reader, err := entry.Open()
		if err != nil {
			return nil
		}
		defer reader.Close()

		raw, err := io.ReadAll(reader)
		if err != nil {
			return nil
		}

		var facts fleetFacts
		if err := json.Unmarshal(raw, &facts); err != nil {
			log.Printf("load: the archive's fleet.json is unreadable: %v", err)
			return nil
		}
		return &facts
	}

	return nil
}

// FleetCommandHandler runs one console line on every server.
//
// The fleet is one world, so its console is one console: "save and stop the world" is not
// six separate decisions.
func FleetCommandHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Command string `json:"command"`
	}
	if err := decodeBody(r, &body); err != nil || strings.TrimSpace(body.Command) == "" {
		fail(w, http.StatusBadRequest, "a command is required")
		return
	}

	out := map[string]string{}
	for _, node := range registry.Hosted() {
		if !isRunning(node.ID) {
			continue
		}

		var answer map[string]string
		if err := registry.Post(node, "/command", map[string]string{"command": body.Command}, &answer, nodes.WriteTimeout); err != nil {
			out[node.ID] = err.Error()
			continue
		}
		out[node.ID] = answer["output"]
	}

	WriteResponse(w, out)
}

// FleetSettingsHandler reads and writes the settings the whole fleet shares.
//
// One copy, read from whichever server answers and written to all of them: a fleet whose
// servers disagree about whether to pause when empty, or about which mod settings are in
// force, is not one world.
func FleetSettingsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		// The settings are a file, not something the game computes. Read them from a
		// running server if there is one, otherwise from a reachable stopped one: the
		// page must not require starting a game to show them.
		if raw, ok := fleetSettingsBytes(); ok {
			w.Header().Set("Content-Type", "application/json;charset=UTF-8")
			_, _ = w.Write(raw)
			return
		}

		// The fleet's own copy, because nobody reachable has the file.
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		if len(canonical.Server) > 0 {
			WriteResponse(w, json.RawMessage(withoutUnsafeSettings(withSettingsDefaults(canonical.Server))))
			return
		}
		WriteResponse(w, map[string]any{})

	case http.MethodPut:
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			fail(w, http.StatusBadRequest, "%s", err)
			return
		}

		// The edit becomes the fleet's copy as well as being written out, so a server that
		// is down during the edit is brought into line when it comes back. The game's own
		// autosave, auto-pause and pause permission are the manager's, whatever the edit
		// said (see withoutUnsafeSettings).
		raw = withoutUnsafeSettings(raw)
		canonical.Server = raw
		storeCanonical()

		out := map[string]string{}
		for _, node := range registry.Hosted() {
			if !isReachable(node.ID) {
				out[node.ID] = "unreachable"
				continue
			}
			if err := registry.Put(node, "/settings", strings.NewReader(string(settingsForNode(raw, node))), nil, nodes.WriteTimeout); err != nil {
				out[node.ID] = err.Error()
				continue
			}
			out[node.ID] = "ok"
		}
		WriteResponse(w, out)

	default:
		fail(w, http.StatusMethodNotAllowed, "GET or PUT")
	}
}

// FleetGameSettingsHandler is the same for the game's own settings file.
func FleetGameSettingsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if raw, ok := fleetGameSettingsBytes(); ok {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(raw)
			return
		}
		fail(w, http.StatusBadGateway, "no reachable server has a game-settings file")

	case http.MethodPut:
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			fail(w, http.StatusBadRequest, "%s", err)
			return
		}

		canonical.Game = raw
		storeCanonical()

		out := map[string]string{}
		for _, node := range registry.Hosted() {
			if !isReachable(node.ID) {
				out[node.ID] = "unreachable"
				continue
			}
			if err := registry.Put(node, "/game-settings", strings.NewReader(string(raw)), nil, nodes.WriteTimeout); err != nil {
				out[node.ID] = err.Error()
				continue
			}
			out[node.ID] = "ok"
		}
		WriteResponse(w, out)

	default:
		fail(w, http.StatusMethodNotAllowed, "GET or PUT")
	}
}

// FleetLogsHandler is one tail per server, which is what the grid of panels reads.
func FleetLogsHandler(w http.ResponseWriter, r *http.Request) {
	out := map[string][]string{}

	for _, node := range registry.Hosted() {
		var lines []string
		if err := registry.Read(node, "/log/tail", &lines); err != nil {
			out[node.ID] = []string{fmt.Sprintf("(no log: %s)", err)}
			continue
		}
		if len(lines) > 60 {
			lines = lines[len(lines)-60:]
		}
		out[node.ID] = lines
	}

	WriteResponse(w, out)
}

// FleetLuaHandler runs raw Lua on one server through the node's /lua endpoint.
//
// It is a debugging and repair tool, not part of the normal control surface. The code
// runs as Factorio's /c, so the save is marked cheated; the caller chooses that.
func FleetLuaHandler(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Instance string `json:"instance"`
		Code     string `json:"code"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	node, known := registry.Get(request.Instance)
	if !known {
		fail(w, http.StatusNotFound, "no such instance: %s", request.Instance)
		return
	}
	if strings.TrimSpace(request.Code) == "" {
		fail(w, http.StatusBadRequest, "code is required")
		return
	}

	var result map[string]any
	if err := registry.Post(node, "/lua", map[string]any{"code": request.Code}, &result, nodes.WriteTimeout); err != nil {
		fail(w, http.StatusBadGateway, "%s refused the Lua: %s", node.ID, err)
		return
	}

	WriteResponse(w, result)
}

// FleetPlatformsHandler is what the fleet's platforms are.
//
// One server holds them -- the space server -- and every other server holds a copy of them,
// so the manager reads the list from where they really are. It is the only thing that has to
// know which server that is, and what to do with the list is its decision rather than any
// one server's.
func FleetPlatformsHandler(w http.ResponseWriter, r *http.Request) {
	space, known := registry.Get("space")
	if !known {
		fail(w, http.StatusBadGateway, "the fleet has no space server")
		return
	}

	raw, err := readAll(space, "/platforms")
	if err != nil {
		fail(w, http.StatusBadGateway, "the space server did not answer: %s", err)
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	if _, err := w.Write(raw); err != nil {
		log.Printf("platforms: writing the answer failed: %v", err)
	}
}

// The fleet's platform list, as last pushed, so an order is only sent when it changed.
var (
	platformsMu       sync.RWMutex
	platformsLast     string
	platformsLastPush time.Time
)

// pushPlatforms sends the fleet's platform list to every server.
//
// The space server is where the platforms really are; every other server holds a copy so
// its players can see the fleet's platforms and launch to them. Reading from where they are
// and pushing to all six is the whole of the synchronisation -- what to do with the list is
// each server's own business, and the mod does it as an order rather than on its own.
//
// Only a change is sent. The list is the same on almost every poll, and an RCON round trip
// per server per poll to say "still nothing" is a cost with no answer to it.
func pushPlatforms() {
	// Retired. The connector mirror is per platform and event-driven. A whole-list push that
	// omits a platform created between the read and the apply is exactly the bug this
	// replaced, and one authoritative list is no longer the model.
	return
	// Never during a conversion. The fleet is stopped and the manager is rebuilding the
	// worlds, so a mirror pushed now would land on servers that are about to be replaced --
	// and a copy taken while a surface is being taken apart is a copy of something that is
	// halfway gone. It runs again as soon as the conversion ends.
	if conversion.isRunning() {
		return
	}

	space, known := registry.Get("space")
	if !known {
		return
	}

	raw, err := readAll(space, "/platforms")
	if err != nil {
		return
	}

	var reply struct {
		Platforms json.RawMessage `json:"platforms"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		log.Printf("platforms: the space server's answer is unreadable: %v", err)
		return
	}

	// What is pushed is what the fleet should have, which is not quite what the space server
	// has: a platform scheduled for deletion is on its way out, and a copy of something that
	// is leaving is a copy everybody should lose now rather than in a tick or two. The
	// decision is made here because it is a decision, and this is the thing that decides.
	var entries []struct {
		Name       string   `json:"name"`
		Index      uint32   `json:"index"`
		Location   string   `json:"location"`
		Connection string   `json:"connection"`
		Distance   *float64 `json:"distance"`
		Paused     bool     `json:"paused"`
		Bays       int      `json:"bays"`
		DeletingIn uint32   `json:"deleting_in"`
	}
	if err := json.Unmarshal(reply.Platforms, &entries); err != nil {
		// An empty list leaves Lua as an object rather than an array.
		entries = nil
	}

	// The layout rides the 10 Hz UDP meta, not the RCON list: a full set of bay offsets
	// made the list's reply too large to decode. Look it up by the same name and index the
	// meta store uses.
	platformState.mu.RLock()
	layouts := make(map[string]string)
	for key, copy := range platformState.instances[space.ID] {
		layouts[key] = copy.Meta.Layout
	}
	platformState.mu.RUnlock()

	// Where each platform is, is part of what is pushed: a copy that stands still while the
	// real platform flies is a copy that says the wrong thing. All of it goes into the list,
	// so a change to any of it is what makes the fleet be told again.
	keeping := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		if entry.DeletingIn > 0 || entry.Name == "" {
			continue
		}
		keeping = append(keeping, map[string]any{
			"name":       entry.Name,
			"location":   entry.Location,
			"connection": entry.Connection,
			"distance":   entry.Distance,
			"paused":     entry.Paused,
			"bays":       entry.Bays,
			"layout":     layouts[platformKey(entry.Name, entry.Index)],
		})
	}

	encoded, err := json.Marshal(keeping)
	if err != nil {
		log.Printf("platforms: could not build the list: %v", err)
		return
	}
	list := string(encoded)

	// The list is pushed on change, and also periodically even when it has not
	// changed. A starter-pack platform is created on a planet, not on the space
	// server, so the space list can stay identical while a planet is holding a
	// native platform that needs adopting. Without the periodic pass the planet
	// mirror was never called again and the adoption waited forever.
	platformsMu.RLock()
	unchanged := platformsLast == list
	lastPush := platformsLastPush
	platformsMu.RUnlock()

	if unchanged && time.Since(lastPush) < 30*time.Second {
		return
	}

	platformsMu.Lock()
	platformsLastPush = time.Now()
	platformsMu.Unlock()

	delivered := 0
	refused := 0

	for _, node := range registry.Hosted() {
		if !isReachable(node.ID) {
			continue
		}
		if err := registry.Post(node, "/platforms/mirror", map[string]any{
			"platforms": json.RawMessage(list),
		}, nil, nodes.WriteTimeout); err != nil {
			refused++
			log.Printf("platforms: %s did not take the list: %v", node.ID, err)
			continue
		}
		delivered++
		log.Printf("platforms: %s has the list", node.ID)
	}

	// Only a list every server took is remembered as delivered. A push that was refused --
	// by a node that had just been replaced, as it happened -- counted as done and was never
	// tried again, and the fleet went on without the platforms it had been told about.
	if refused == 0 && delivered > 0 {
		platformsMu.Lock()
		platformsLast = list
		platformsMu.Unlock()
	}
}

// saveConflict is one thing in an archive that the current settings do not have. A custom
// world that is not in the fleet has nowhere to be restored to; a surface that is not on its
// instance would be skipped, and would stop being saved with the fleet from then on.
type saveConflict struct {
	Kind    string `json:"kind"` // "world" or "surface"
	ID      string `json:"id"`
	Name    string `json:"name"`
	Surface string `json:"surface,omitempty"`
}

func saveConflicts(facts *fleetFacts) []saveConflict {
	out := []saveConflict{}
	if facts == nil {
		return out
	}

	current := map[string]nodes.Node{}
	for _, node := range registry.List() {
		current[node.ID] = node
	}

	// A world made with a different mod set is not going to run on this one: the game
	// refuses a save whose mods are missing, and a mod that is present in another version
	// is a desync waiting to happen.
	if len(facts.Mods) > 0 {
		current := map[string]string{}
		for _, mod := range loadModSet().Mods {
			current[mod.Name] = mod.Version
			if !mod.Enabled {
				current[mod.Name] = "disabled"
			}
		}
		different := false
		for _, mod := range facts.Mods {
			version := mod.Version
			if !mod.Enabled {
				version = "disabled"
			}
			if current[mod.Name] != version {
				different = true
				break
			}
		}
		if len(current) != len(facts.Mods) {
			different = true
		}
		if different {
			out = append(out, saveConflict{
				Kind: "mods", Name: "the save's mod set",
			})
		}
	}

	for _, saved := range facts.Topology {
		if saved.Kind != "custom" || saved.External {
			continue
		}

		now, found := current[saved.ID]
		if !found {
			out = append(out, saveConflict{Kind: "world", ID: saved.ID, Name: saved.Name})
			continue
		}

		have := map[string]bool{}
		for _, surface := range now.Surfaces {
			have[surface.ID] = true
		}
		for _, surface := range saved.Surfaces {
			if surface.ID != "" && !have[surface.ID] {
				out = append(out, saveConflict{
					Kind: "surface", ID: saved.ID, Name: saved.Name, Surface: surface.ID,
				})
			}
		}
	}

	return out
}

// FleetSaveDetailHandler is what one fleet save holds.
//
// A fleet save is six servers' saves and the facts about them, so this answers with each
// server's file and its size, plus what the archive remembers: the mods it was made with,
// the builds, and when. It is what the page shows when somebody clicks a save.
func FleetSaveDetailHandler(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(filepath.Base(muxVar(r, "save")), ".zip")
	path := filepath.Join(fleetSavesDir(), name+".zip")

	archive, err := zip.OpenReader(path)
	if err != nil {
		fail(w, http.StatusNotFound, "no save called %q: %s", name, err)
		return
	}
	defer archive.Close()

	type entry struct {
		Server   string    `json:"server"`
		World    string    `json:"world,omitempty"`
		Kind     string    `json:"kind,omitempty"`
		Surfaces []string  `json:"surfaces,omitempty"`
		Size     int64     `json:"size"`
		Time     time.Time `json:"time"`
	}

	out := struct {
		Name      string         `json:"name"`
		Size      int64          `json:"size"`
		Entries   []entry        `json:"entries"`
		Facts     *fleetFacts    `json:"facts,omitempty"`
		Metadata  *fleetMetadata `json:"metadata,omitempty"`
		Conflicts []saveConflict `json:"conflicts"`
	}{Name: name, Entries: []entry{}, Conflicts: []saveConflict{}}

	if info, err := os.Stat(path); err == nil {
		out.Size = info.Size()
	}

	facts := readFleetFacts(archive.File)
	worlds := map[string]fleetWorld{}
	if facts != nil {
		for _, world := range facts.Worlds {
			worlds[world.ID] = world
		}

		// Archives written before the world map existed still say which instance they
		// hold in their topology; deriving it keeps an old save readable.
		if len(worlds) == 0 {
			for _, node := range facts.Topology {
				worlds[node.ID] = fleetWorld{
					Entry: node.ID + ".zip", ID: node.ID, Name: node.Name,
					Kind: node.Kind, Surfaces: surfaceIDs(node),
				}
			}
		}
	}

	for _, file := range archive.File {
		if file.Name == "fleet.json" || file.Name == "metadata.json" {
			continue
		}

		id := strings.TrimSuffix(filepath.Base(file.Name), ".zip")
		item := entry{
			Server: id,
			Size:   int64(file.UncompressedSize64),
			Time:   file.Modified,
		}
		if world, known := worlds[id]; known {
			item.World, item.Kind = world.Name, world.Kind
			item.Surfaces = world.Surfaces
		}
		out.Entries = append(out.Entries, item)
	}

	sort.Slice(out.Entries, func(i, j int) bool { return out.Entries[i].Server < out.Entries[j].Server })
	out.Facts = facts
	out.Metadata = readFleetMetadata(archive.File)
	out.Conflicts = saveConflicts(facts)

	WriteResponse(w, out)
}
