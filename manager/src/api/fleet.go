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

	"github.com/OpenFactorioServerManager/factorio-server-manager/factorio"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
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
	// The ledger that belongs to this exact save. Loading an older archive restores this
	// snapshot too, so future cargo cannot leak into a rewind.
	LedgerVersion  int    `json:"ledger_version,omitempty"`
	LedgerChecksum string `json:"ledger_checksum,omitempty"`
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
	raw, err := os.ReadFile(profileMetaPath("loaded"))
	if err != nil {
		return "", 0
	}
	name := strings.TrimSpace(string(raw))
	return name, fleetSaveTotalRAM(filepath.Join(fleetSavesDir(), name+".zip"))
}

func fleetSavesDir() string {
	dir := profileAutosaveDir()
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
	if !hasActiveProfile() {
		fail(w, http.StatusConflict, "no profile is selected; import or select one in Profile first")
		return
	}
	if activeProfileIsSingle() {
		fail(w, http.StatusConflict, "this is a Single Server profile; start it from Control")
		return
	}
	if err := ledgerCheckDBFile(ledgerPath()); err != nil {
		fail(w, http.StatusConflict, "the connector ledger is not ready; open Profile → Debug → Ledger and rebuild it first: %s", err)
		return
	}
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

	// Every instance that is about to boot must report connector_ready before the startup
	// pre-sync runs. The expected set is taken now, while the nodes are still stopped.
	beginConnectorStartup(registry.Hosted())

	// The space server is the source of truth for the real fleet platforms. Start it first
	// and wait for its platform meta to arrive, then open the planets: a planet that boots
	// before space has nothing to pull and its copy is wrong until the next push. The
	// connector is the exception: its source is the planet hub, applied by the pre-sync.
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
		safego.Go("the fleet start follow-up", func() {
			defer endConnectorStartup()
			for _, node := range list {
				waitForRunning(node, 10)
			}
			// The saves a start opens were taken with the fleet paused, so the pause is in
			// them. Clear it before anything else: a paused world shows 60 UPS and plays
			// nothing, and the speed control cannot tell the difference. The mod's first
			// tick, which sends connector_ready, only runs once the world is unpaused.
			unpauseFleet()
			pushTopology()
			pushFleetMods()
			normaliseSettings()
			// Wait for every instance to report that its mod is loaded before the one
			// sweep. The timeout still runs the sweep, because RCON is the repair.
			awaitConnectorStartup(120 * time.Second)
			// The ledger is the canonical connector picture. Apply it before the one live
			// reconcile, one item at a time, so a large hub does not become one long tick.
			for _, node := range list {
				if err := ledgerApplyToNode(node); err != nil {
					log.Printf("start: ledger apply to %s failed: %v", node.ID, err)
				}
			}
			// The one sweep: every server is up, so pause the fleet, read each connector on
			// both sides, apply the planet hub's state to the space side, then resume.
			// After this the mirror is event-driven; there is no periodic platform push.
			reconcileConnectors()
			// A start is a new session. Take the save now so the game's "time since last
			// saved" begins at zero instead of at the last shutdown.
			if _, err := saveWorld("start"); err != nil {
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
	markStarted(node.ID)
	return "ok"
}

func FleetStopHandler(w http.ResponseWriter, r *http.Request) {
	fleetOperation()
	discardConnectorStartup()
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
	discardConnectorStartup()
	WriteResponse(w, fleetAction("/kill", map[string]string{}, nodes.WriteTimeout, true))
}

// unpauseFleet clears the script pause on every running server. Used after anything that
// opened a save: a save taken while paused contains the pause, so every start would otherwise
// come up frozen.
func unpauseFleet() {
	// The servers finish opening their saves at different times. One RCON attempt per
	// server can land before its game is listening, and a failed attempt leaves that game
	// paused, which in turn prevents the connector from ever reporting ready. Retry the
	// whole fleet until every running server has accepted the unpause.
	deadline := time.Now().Add(8 * time.Minute)
	for {
		out := fleetAction("/pause", map[string]bool{"paused": false}, nodes.WriteTimeout, true)
		allOK := true
		for _, result := range out {
			if result != "ok" {
				allOK = false
				break
			}
		}
		if allOK || time.Now().After(deadline) {
			log.Printf("pause: cleared on %v", out)
			return
		}
		time.Sleep(5 * time.Second)
	}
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

	// A bundle is the whole world. A server that is down has a save from an older moment,
	// and silently mixing it in would present six files as one state.
	stopped := []string{}
	for _, node := range servers {
		if !isRunning(node.ID) {
			stopped = append(stopped, node.ID)
		}
	}
	if len(stopped) > 0 {
		sort.Strings(stopped)
		return fmt.Errorf("the world cannot be saved while %s stopped", strings.Join(stopped, ", "))
	}

	named := map[string]fleetSaveMeta{}
	for _, node := range servers {
		// The fleet is paused for the save. The console path works in that state; the
		// connector's UDP save call does not, because a paused game runs no ticks and
		// therefore drains no UDP packets.
		if err := registry.Post(node, "/save", map[string]string{}, nil, nodes.WriteTimeout); err != nil {
			return fmt.Errorf("%s did not write its save: %w", node.ID, err)
		}
		named[node.ID] = fleetSaveMeta{file: node.ID + ".zip"}
	}

	if err := waitForSaves(started, servers); err != nil {
		return err
	}
	if err := ledgerCheckDBFile(ledgerPath()); err != nil {
		return fmt.Errorf("the ledger is not ready; run the Debug Ledger rebuild first: %w", err)
	}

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

	ledgerTempDir, err := os.MkdirTemp("", "fms-ledger-save-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(ledgerTempDir)
	snapshotPath := filepath.Join(ledgerTempDir, "ledger.db")
	if err := ledgerSnapshot(snapshotPath); err != nil {
		return fmt.Errorf("the ledger snapshot failed: %w", err)
	}
	manifest, err := ledgerArchiveManifest(snapshotPath)
	if err != nil {
		return fmt.Errorf("the ledger manifest failed: %w", err)
	}
	manifestBytes, err := ledgerManifestJSON(manifest)
	if err != nil {
		return err
	}
	facts.LedgerVersion = manifest.Version
	facts.LedgerChecksum = manifest.Checksum

	for _, node := range servers {
		live := filepath.Join(profileSavesDir(), node.ID+".zip")
		source, err := os.Open(live)
		if err != nil {
			archive.Close()
			return fmt.Errorf("%s has no live save at %s: %w", node.ID, live, err)
		}

		header := &zip.FileHeader{Name: node.ID + ".zip", Method: zip.Deflate, Modified: time.Now()}
		writer, err := archive.CreateHeader(header)
		if err != nil {
			source.Close()
			archive.Close()
			return err
		}

		copied, err := io.Copy(writer, source)
		source.Close()
		if err != nil {
			archive.Close()
			return err
		}
		written[node.ID] = true

		if health, err := registry.Health(node); err == nil {
			facts.Versions[node.ID] = health.Version
		}
		log.Printf("fleet save: %s (%d bytes)", node.ID, copied)
	}

	// What the archive is, now that the entries are known.
	facts.Worlds = worldsFor(servers, written)
	for i := range facts.Worlds {
		if meta, ok := named[facts.Worlds[i].ID]; ok {
			facts.Worlds[i].Save = meta.file
			facts.Worlds[i].Tick = meta.tick
		}
	}

	ledgerFile, err := os.Open(snapshotPath)
	if err != nil {
		archive.Close()
		return err
	}
	ledgerHeader := &zip.FileHeader{Name: "ledger.db", Method: zip.Deflate, Modified: time.Now()}
	ledgerWriter, err := archive.CreateHeader(ledgerHeader)
	if err != nil {
		ledgerFile.Close()
		archive.Close()
		return err
	}
	if _, err := io.Copy(ledgerWriter, ledgerFile); err != nil {
		ledgerFile.Close()
		archive.Close()
		return err
	}
	ledgerFile.Close()
	manifestWriter, err := archive.Create("ledger.json")
	if err != nil {
		archive.Close()
		return err
	}
	if _, err := manifestWriter.Write(manifestBytes); err != nil {
		archive.Close()
		return err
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

	expected := []string{"fleet.json", "ledger.db", "ledger.json"}
	for _, node := range servers {
		expected = append(expected, node.ID+".zip")
	}
	if err := verifyArchive(path, expected); err != nil {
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

	// The archive is checked before anything is stopped. A missing world or ledger must
	// leave the running fleet exactly where it is.
	if err := preflightFleetSave(&archive.Reader, name); err != nil {
		fail(w, http.StatusConflict, "cannot load %s: %s", name, err)
		return
	}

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
		if entry.Name == "fleet.json" || entry.Name == "ledger.db" || entry.Name == "ledger.json" {
			continue
		}

		id := strings.TrimSuffix(filepath.Base(entry.Name), ".zip")
		if _, known := registry.Get(id); !known {
			log.Printf("load: %s is not in the topology, skipping", entry.Name)
			continue
		}

		save, err := entry.Open()
		if err != nil {
			log.Printf("load: %s unreadable: %v", id, err)
			continue
		}

		if err := os.MkdirAll(profileSavesDir(), 0o755); err != nil {
			save.Close()
			log.Printf("load: %s has no directory: %v", id, err)
			continue
		}
		target := filepath.Join(profileSavesDir(), id+".zip")
		partial := target + ".part"
		file, err := os.Create(partial)
		if err == nil {
			_, err = io.Copy(file, save)
			if err == nil {
				err = file.Sync()
			}
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
		}
		save.Close()
		if err == nil {
			err = os.Rename(partial, target)
		}
		if err != nil {
			_ = os.Remove(partial)
			log.Printf("load: %s could not be written: %v", id, err)
			continue
		}

		restored = append(restored, id)
		log.Printf("load: %s", id)
	}

	// The ledger belongs to this archive, not to the world that was just replaced. Restore
	// it after the saves and before any node starts, so the startup gate reads the rewind's
	// ledger rather than the future one.
	if err := restoreLedgerEntry(&archive.Reader, name); err != nil {
		fail(w, http.StatusConflict, "cannot restore the ledger from %s: %s", name, err)
		return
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

	_ = os.MkdirAll(activeProfile().MetaDir, 0o755)
	_ = os.WriteFile(profileMetaPath("loaded"), []byte(name), 0o644)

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

		// The started instances are the ones that must report ready before the pre-sync.
		startNodes := make([]nodes.Node, 0, len(restored))
		for _, id := range restored {
			if node, known := registry.Get(id); known {
				startNodes = append(startNodes, node)
			}
		}
		beginConnectorStartup(startNodes)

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
			// A load is a start, so the manager must expect these servers to be running. It
			// used to start them and leave every one marked `stopped`, which read as a stop
			// that had hung -- five games up under an expectation of stopped.
			markExpected(id, "/start")

			started[id] = "ok"
			opened[id] = id + ".zip"
			log.Printf("load: %s starts on %s", id, opened[id])
			markStarted(id)

			// The world's speeds go back on with it.
			safego.Go("a stored speed", func() { enforceStoredSpeed(id) })
		}
	}

	if len(restored) > 0 {
		safego.Go("the load follow-up", func() {
			defer endConnectorStartup()
			// The archive's saves were taken paused. Without this the loaded world runs no
			// ticks and every player sees a frozen map at 60 UPS. The mod's first tick,
			// which sends connector_ready, only runs once the world is unpaused.
			unpauseFleet()
			// A load is a fleet start in everything but name. The connector reconcile, the
			// topology and the settings all have to run here too; the start route did this
			// and the load route did not, so a loaded world was left without the one sweep
			// that puts the two sides of every connector back together.
			pushTopology()
			pushFleetMods()
			normaliseSettings()
			awaitConnectorStartup(120 * time.Second)
			// A loaded archive carries its own ledger, and that ledger is the authority for
			// this world -- but it was written from a live state that may have drifted, so it
			// is rebuilt from the hubs first, by the same rule a fresh one uses: the least
			// count of each item across the two sides. Load is the only other moment a hub is
			// a source.
			ledgerRebuildFromHubs(restored)
			for _, id := range restored {
				if node, known := registry.Get(id); known {
					if err := ledgerApplyToNode(node); err != nil {
						log.Printf("load: ledger apply to %s failed: %v", id, err)
					}
				}
			}
			reconcileConnectors()
			if _, err := saveWorld("post-load"); err != nil {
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

// FleetConfigHandler is the profile's config.ini, parsed for the game settings page.
func FleetConfigHandler(w http.ResponseWriter, r *http.Request) {
	raw, err := os.ReadFile(activeProfile().Config)
	if err != nil {
		WriteResponse(w, map[string]any{})
		return
	}
	parsed, err := factorio.LoadConfig(raw)
	if err != nil {
		fail(w, http.StatusInternalServerError, "%s", err)
		return
	}
	WriteResponse(w, parsed)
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

		// The edit becomes the profile's copy. A node writes its own runtime settings from
		// it on start, so a server that is down during the edit is brought into line when it
		// comes back. The game's own autosave, auto-pause and pause permission are the
		// manager's, whatever the edit said (see withoutUnsafeSettings).
		raw = withoutUnsafeSettings(raw)
		canonical.Server = raw
		storeCanonical()
		WriteResponse(w, map[string]string{"written": "server-settings.json"})

	default:
		fail(w, http.StatusMethodNotAllowed, "GET or PUT")
	}
}

// FleetGameSettingsHandler is the same for the game's own settings file.
func FleetGameSettingsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		WriteResponse(w, fleetGameSettingsView())

	case http.MethodPut, http.MethodPost:
		if id := firstRunningHosted(); id != "" {
			fail(w, http.StatusConflict, "%s is running; stop the fleet before changing game settings", id)
			return
		}

		if r.Method == http.MethodPost {
			applyFleetGameSettingsChanges(w, r)
			return
		}

		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			fail(w, http.StatusBadRequest, "%s", err)
			return
		}

		backupGameSettings()
		canonical.Game = raw
		storeCanonical()
		WriteResponse(w, map[string]string{"written": "mod-settings.dat"})

	default:
		fail(w, http.StatusMethodNotAllowed, "GET, PUT or POST")
	}
}

// fleetGameSettingsView is the parsed profile mod-settings.dat, with each setting's
// declaration attached so the editor knows its type and bounds.
func fleetGameSettingsView() map[string]any {
	raw, found := fleetGameSettingsBytes()

	var settings *factorio.ModSettings
	if found {
		parsed, err := factorio.ParseModSettings(raw)
		if err == nil {
			settings = parsed
		}
	}

	sections := factorio.SettingsDict{}
	if settings != nil {
		sections = settings.Sections
	}

	reference := settingsReferenceResponse()
	declarations := reference.SettingDeclarations()
	for i := range sections {
		entries, ok := sections[i].Value.(factorio.SettingsDict)
		if !ok {
			continue
		}
		for j := range entries {
			declaration, known := declarations[entries[j].Key]
			if !known {
				continue
			}
			if setting, ok := entries[j].Value.(factorio.SettingsDict); ok {
				setting.Set("declaration", declaration)
				entries[j].Value = setting
			}
		}
		sections[i].Value = entries
	}

	return map[string]any{
		"path":     filepath.Join(activeProfile().ModsDir, factorio.ModSettingsFile),
		"found":    settings != nil,
		"sections": sections,
		"reference": map[string]any{
			"present":  reference.Present,
			"current":  reference.Current,
			"settings": len(declarations),
			"takenAt":  referenceTakenAt(reference),
		},
	}
}

// applyFleetGameSettingsChanges edits the profile's mod-settings.dat.
func applyFleetGameSettingsChanges(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Changes []struct {
			Section string `json:"section"`
			Name    string `json:"name"`
			Value   string `json:"value"`
			Force   bool   `json:"force"`
		} `json:"changes"`
	}
	if err := decodeBody(r, &request); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}

	path := filepath.Join(activeProfile().ModsDir, factorio.ModSettingsFile)
	current, err := os.ReadFile(path)
	if err != nil {
		fail(w, http.StatusNotFound, "there is no %s in this profile to write to", factorio.ModSettingsFile)
		return
	}

	settings, err := factorio.ParseModSettings(current)
	if err != nil {
		fail(w, http.StatusInternalServerError, "cannot read %s: %s", factorio.ModSettingsFile, err)
		return
	}

	declarations := settingsReferenceResponse().SettingDeclarations()
	for _, change := range request.Changes {
		declaration, known := declarations[change.Name]
		if !known && !change.Force {
			fail(w, http.StatusConflict, "%s is not declared by any installed mod", change.Name)
			return
		}
		if err := factorio.ApplySettingChange(settings, declaration, known, change.Section, change.Name, change.Value); err != nil {
			fail(w, http.StatusBadRequest, "%s", err)
			return
		}
	}

	encoded, err := factorio.EncodeModSettings(settings)
	if err != nil {
		fail(w, http.StatusInternalServerError, "cannot encode the settings: %s", err)
		return
	}

	backupGameSettings()
	canonical.Game = encoded
	storeCanonical()
	WriteResponse(w, map[string]any{"written": len(request.Changes), "path": path})
}

// backupGameSettings keeps the previous file beside the new one.
func backupGameSettings() {
	path := filepath.Join(activeProfile().ModsDir, factorio.ModSettingsFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	_ = os.WriteFile(path+".bak", raw, 0o644)
}

// FleetLogsHandler is the manager's log and one tail per server. The interface reads it as
// a source list rather than a grid of panels.
func FleetLogsHandler(w http.ResponseWriter, r *http.Request) {
	servers := map[string][]string{}

	for _, node := range registry.Hosted() {
		var lines []string
		if err := registry.Read(node, "/log/tail", &lines); err != nil {
			servers[node.ID] = []string{fmt.Sprintf("(no log: %s)", err)}
			continue
		}
		if len(lines) > 200 {
			lines = lines[len(lines)-200:]
		}
		servers[node.ID] = lines
	}

	WriteResponse(w, map[string]any{
		"manager": ManagerLogLines(200),
		"ledger":  LedgerLogLines(500),
		"servers": servers,
	})
}

// LedgerLogHandler serves the ledger's own log and reads no node: the page has to open while
// the fleet is down, and while a profile other than the one that produced the lines is active.
// It is diagnostic, so it is open to any authenticated account.
func LedgerLogHandler(w http.ResponseWriter, r *http.Request) {
	count := 500
	if raw := r.URL.Query().Get("count"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			count = parsed
		}
	}
	WriteResponse(w, map[string]any{
		"lines": LedgerLogLines(count),
		"at":    time.Now().UTC(),
	})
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
