package node

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// One Factorio server, as this node's own business.
//
// The node exists rather than a baked image because the version is a runtime
// decision here: a server moves to a new build through this API without the stack
// being redeployed. Nothing in this file knows that other servers exist.

type Node struct {
	mu sync.Mutex

	dir      string // where this node's Factorio build lives
	cacheDir string // shared downloads, so a version is fetched once per host
	staging  string // swap space for an upgrade

	instance string
	name     string
	gamePort int
	rconPort int
	rconPass string
	stateDir string

	cmd       *exec.Cmd
	installed string // the version currently on disk
	startedAt time.Time

	// The loop and everything it owns. See loop.go: one at a time, always.
	jobs          chan job
	game          *rconConn
	state         stateStore
	events        eventBuffer
	interval      time.Duration
	lastHousekeep time.Time
	wake          chan struct{}
	identified    bool

	log *logRing

	desired []Mod

	// The last telemetry sample, so the next one can turn two ticks into a real UPS.
	lastTelemetryTick uint64
	lastTelemetryAt   time.Time

	// The seed every world this fleet makes is generated from.
	mapSeed string
}

func NewNode(cfg Config) *Node {
	return &Node{
		dir:      cfg.FactorioDir,
		cacheDir: cfg.CacheDir,
		staging:  cfg.FactorioDir + ".staging",
		instance: cfg.Instance,
		name:     cfg.ServerName,
		gamePort: cfg.GamePort,
		rconPort: cfg.RCONPort,
		rconPass: cfg.RCONPass,
		stateDir: cfg.StateDir,
		interval: cfg.PollEvery,
		jobs:     make(chan job, queueDepth),
		wake:     make(chan struct{}, 1),
		game:     &rconConn{host: "127.0.0.1", port: cfg.RCONPort, pass: cfg.RCONPass},
		log:      newLogRing(cfg.LogRingSize),
		mapSeed:  cfg.MapSeed,
	}
}

func (n *Node) binary() string { return filepath.Join(n.dir, "bin", "x64", "factorio") }

// activeProfile is the profile the manager currently points every instance at. A standalone
// node without a profile keeps its old layout, which is what lets the binary still run one
// server on a host that has no manager.
func (n *Node) activeProfile() (profile.Paths, bool) {
	paths, err := profile.Active()
	if err != nil {
		return profile.Paths{}, false
	}
	return paths, true
}

func (n *Node) savesDir() string {
	if paths, ok := n.activeProfile(); ok {
		return paths.SavesDir
	}
	return filepath.Join(n.dir, "saves")
}

func (n *Node) runtimeDir() string {
	if paths, ok := n.activeProfile(); ok {
		return filepath.Join(paths.RuntimeDir, n.instance)
	}
	return filepath.Join(n.dir, "runtime", n.instance)
}

func (n *Node) save() string {
	return filepath.Join(n.savesDir(), n.instance+".zip")
}

func (n *Node) settings() string {
	return filepath.Join(n.runtimeDir(), "server-settings.json")
}

func (n *Node) configFile() string {
	return filepath.Join(n.runtimeDir(), "config.ini")
}

func (n *Node) desiredPath() string {
	if paths, ok := n.activeProfile(); ok {
		return filepath.Join(paths.RuntimeDir, n.instance, "desired-mods.json")
	}
	return filepath.Join(n.stateDir, "desired-mods.json")
}

func (n *Node) processRunning() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cmd != nil
}

func (n *Node) installedVersion() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.installed
}

func (n *Node) started() time.Time {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.startedAt
}

// ensureInstalled puts the requested version on disk if it is not already there.
func (n *Node) ensureInstalled(version string) error {
	n.mu.Lock()
	current, dir := n.installed, n.dir
	n.mu.Unlock()

	if current == version && fileExists(filepath.Join(dir, "bin", "x64", "factorio")) {
		return nil
	}

	archive, err := n.fetch(version)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	// Extracted straight over the directory rather than wiped and swapped: files
	// bind-mounted into here -- the admin list, the mods -- cannot be unlinked, so
	// removing the parent fails with "device or resource busy". The archive holds
	// a single top-level factorio/ directory, hence the strip.
	//
	// GNU tar handles the .tar.xz directly; Go's stdlib has no xz reader.
	extract := exec.Command("tar", "-xf", archive, "-C", dir, "--strip-components=1")
	if out, err := extract.CombinedOutput(); err != nil {
		return fmt.Errorf("extracting %s: %w: %s", archive, err, out)
	}

	if !fileExists(n.binary()) {
		return fmt.Errorf("archive %s did not contain a factorio build", archive)
	}

	n.mu.Lock()
	n.installed = version
	n.mu.Unlock()

	log.Printf("[%s] installed Factorio %s", n.instance, version)
	return nil
}

// fetch returns the cached archive for a version, downloading it once per host.
func (n *Node) fetch(version string) (string, error) {
	if err := os.MkdirAll(n.cacheDir, 0o755); err != nil {
		return "", err
	}

	archive := filepath.Join(n.cacheDir, "factorio-"+version+".tar.xz")
	if info, err := os.Stat(archive); err == nil && info.Size() > 0 {
		return archive, nil
	}

	url := fmt.Sprintf("https://www.factorio.com/get-download/%s/headless/linux64", version)
	log.Printf("[%s] downloading Factorio %s", n.instance, version)

	response, err := http.Get(url)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("downloading %s: %s", version, response.Status)
	}

	// Written to a temporary name and renamed, so an interrupted fetch never
	// leaves a short archive that the next start would hand to the game.
	partial := archive + ".part"
	file, err := os.Create(partial)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(file, response.Body); err != nil {
		file.Close()
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(partial, archive); err != nil {
		return "", err
	}

	log.Printf("[%s] cached %s", n.instance, archive)
	return archive, nil
}

// writeSettings only fills in a runtime file the manager has not written. The canonical
// settings live in the profile; regenerating them on every start would throw away what the
// settings page saved.
func (n *Node) writeSettings() error {
	if fileExists(n.settings()) {
		return nil
	}

	settings := map[string]any{
		"name":                      n.name,
		"description":               "managed by the fleet manager",
		"tags":                      []string{},
		"max_players":               20,
		"visibility":                map[string]any{"public": false, "lan": true},
		"username":                  "",
		"password":                  "",
		"token":                     "",
		"game_password":             "",
		"require_user_verification": false,
		"allow_commands":            "true",
		// Autosave off. The fleet is saved on command, all six together, so an autosave
		// arriving on one server in the middle of that is a save of a world that is not
		// the fleet's world yet.
		"autosave_interval":              0,
		"autosave_slots":                 3,
		"afk_autokick_interval":          0,
		"auto_pause":                     false,
		"only_admins_can_pause_the_game": false,
		"autosave_only_on_server":        true,
		"non_blocking_saving":            false,
	}

	if err := os.MkdirAll(filepath.Dir(n.settings()), 0o755); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(n.settings(), encoded, 0o644)
}

// start brings the server up, optionally on a named save. It must be called from
// the loop.
func (n *Node) start(version, save string) error {
	if n.processRunning() {
		return fmt.Errorf("already running")
	}

	if err := n.ensureInstalled(version); err != nil {
		return err
	}
	if err := os.MkdirAll(n.savesDir(), 0o755); err != nil {
		return err
	}

	// The profile is the source of every local path and every setting. SyncRuntime writes
	// the per-instance config, the named settings file and the saves symlink; it is safe to
	// repeat on every start.
	if paths, ok := n.activeProfile(); ok {
		if err := profile.SyncRuntime(paths, n.instance, n.name, n.dir); err != nil {
			return fmt.Errorf("the profile's runtime files could not be written: %w", err)
		}
	}

	// The mod set goes in before the process, not after.
	//
	// This is the bug that left one node in the test stack reporting "unknown
	// command" for the mod's own interface: the set arrived while the server was
	// already up, Factorio had read mod-list.json at start, and nothing ever
	// reloaded it. A server therefore starts with whatever it was told to run.
	if err := n.applyDesiredMods(); err != nil {
		return fmt.Errorf("the mod set could not be applied before start: %w", err)
	}

	if err := n.writeSettings(); err != nil {
		return err
	}

	// The shared saves directory holds every instance's world, so a start always names
	// this instance's own file. "Load latest" would pick another server's save.
	target := n.save()
	if _, err := os.Stat(target); err != nil {
		log.Printf("[%s] nothing to load, creating %s", n.instance, target)
		if err := n.createSave(filepath.Base(target)); err != nil {
			return fmt.Errorf("creating the save: %w", err)
		}
	}

	args := []string{
		"--server-settings", n.settings(),
		"--port", fmt.Sprint(n.gamePort),
		"--bind", "0.0.0.0",
		"--rcon-port", fmt.Sprint(n.rconPort),
		"--rcon-password", n.rconPass,
		// Server-side events (a platform docking, for one) are pushed to this container's
		// local UDP listener; the mod cannot open a socket without this flag. It takes the
		// game's local UDP port, which must be distinct per instance.
		"--enable-lua-udp", fmt.Sprint(n.rconPort + 100),
	}

	if paths, ok := n.activeProfile(); ok {
		args = append(args, "--mod-directory", paths.ModsDir)
		if fileExists(n.configFile()) {
			args = append(args, "--config", n.configFile())
		}
	}
	args = append(args, "--start-server", target)

	cmd := exec.Command(n.binary(), args...)
	cmd.Dir = n.dir

	// The game's own output is kept in two places on purpose: the container's log,
	// which is what `docker logs` reads, and a ring the manager tails. Wiring them
	// as one writer means neither can drift from the other.
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		return err
	}

	safeGo("the game's stdout reader", func() { n.tee(stdout) })
	safeGo("the game's stderr reader", func() { n.tee(stderr) })

	n.mu.Lock()
	n.cmd = cmd
	n.startedAt = time.Now()
	n.identified = false
	n.mu.Unlock()

	// The socket belonged to the process that just exited.
	n.game.close()

	log.Printf("[%s] started pid %d on port %d", n.instance, cmd.Process.Pid, n.gamePort)

	// Reaped in the background so a crashed server is noticed rather than silently
	// leaving the node believing it is Running.
	safeGo("the process reaper", func() {
		err := cmd.Wait()

		n.mu.Lock()
		if n.cmd == cmd {
			n.cmd = nil
			n.identified = false
		}
		n.mu.Unlock()

		n.game.close()
		log.Printf("[%s] exited: %v", n.instance, err)
	})

	return nil
}

// stop asks the game to save and quit, and kills it if that does not take.
// It must be called from the loop.
func (n *Node) stop() error {
	if !n.processRunning() {
		return fmt.Errorf("not running")
	}

	// A stop writes nothing. Saving is the manager's, one moment across the fleet, and an
	// instance that saves on its way out is a planet from a different moment than the
	// others. Save-and-stop asks the manager to save first, then kills.
	if _, err := n.rconCommand("/quit"); err == nil {
		if n.waitForExit(30 * time.Second) {
			return nil
		}
	}

	log.Printf("[%s] quit did not take, killing", n.instance)

	n.mu.Lock()
	cmd := n.cmd
	n.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Kill(); err != nil {
		return err
	}

	// Wait for the reaper to clear the process before returning. start() refuses
	// to run while one is still recorded, so returning early made a restart fail
	// with "already running" the moment it was called.
	if !n.waitForExit(10 * time.Second) {
		return fmt.Errorf("process did not exit")
	}
	return nil
}

// restart is stop then start, and it goes through the loop as one job so nothing
// can slip between the two halves.
func (n *Node) restart(version string) error {
	if n.processRunning() {
		if err := n.stop(); err != nil {
			return err
		}
	}
	if version == "" {
		version = n.installedVersion()
	}
	return n.start(version, "")
}

// kill ends the process immediately, without asking it to save.
//
// It exists because the interface has always offered it and because a wedged server
// sometimes has to go now: it is the only path that does not wait for the game to
// agree. Must be called from the loop.
func (n *Node) kill() error {
	n.mu.Lock()
	cmd := n.cmd
	n.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return fmt.Errorf("not running")
	}

	if err := cmd.Process.Kill(); err != nil {
		return err
	}
	if !n.waitForExit(10 * time.Second) {
		return fmt.Errorf("process did not exit")
	}

	return nil
}

// waitForExit blocks until the reaper has cleared the running process.
func (n *Node) waitForExit(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !n.processRunning() {
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}

// latestSave is this instance's live save. The shared saves directory holds every
// instance's world, so the newest file in it is not necessarily this server's.
func (n *Node) latestSave() (string, error) {
	target := n.save()
	if _, err := os.Stat(target); err != nil {
		return "", err
	}
	return target, nil
}

// savePath is the save the manager bundles.
func (n *Node) savePath() string {
	return n.save()
}

// createSave runs the game binary with --create. It must be called from the loop,
// because it is a process, not a file write.
func (n *Node) createSave(name string) error {
	if err := os.MkdirAll(n.savesDir(), 0o755); err != nil {
		return err
	}

	args := []string{}
	if paths, ok := n.activeProfile(); ok {
		args = append(args, "--mod-directory", paths.ModsDir)
		if fileExists(n.configFile()) {
			args = append(args, "--config", n.configFile())
		}
	}
	if settings, err := n.writeMapGenSettings(); err != nil {
		log.Printf("[%s] no map generator settings: %v", n.instance, err)
	} else if settings != "" {
		args = append(args, "--map-gen-settings", settings)
	}

	target := filepath.Join(n.savesDir(), filepath.Base(name))
	args = append(args, "--create", target)

	create := exec.Command(n.binary(), args...)
	create.Dir = n.dir
	if out, err := create.CombinedOutput(); err != nil {
		return fmt.Errorf("creating %s: %w: %s", name, err, out)
	}
	return nil
}

// writeMapGenSettings puts a map generator settings file in place carrying this fleet's
// seed, so every server's world is generated from the same one.
//
// The game ships an example with every field it expects, so that is copied and only the
// seed is changed: writing a short file of our own would rely on the rest defaulting,
// which is not something the loader promises.
func (n *Node) writeMapGenSettings() (string, error) {
	paths, inProfile := n.activeProfile()
	if inProfile && fileExists(paths.MapGen) {
		return paths.MapGen, nil
	}
	if n.mapSeed == "" {
		return "", nil
	}

	seed, err := strconv.ParseUint(n.mapSeed, 10, 32)
	if err != nil {
		return "", fmt.Errorf("MAP_SEED must be a whole number: %w", err)
	}

	raw, err := os.ReadFile(filepath.Join(n.dir, "data", "map-gen-settings.example.json"))
	if err != nil {
		return "", err
	}

	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		return "", err
	}
	settings["seed"] = seed

	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return "", err
	}

	path := filepath.Join(n.dir, "config", "map-gen-settings.json")
	if inProfile {
		path = paths.MapGen
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, encoded, 0o644); err != nil {
		return "", err
	}

	return path, nil
}

// replaceSave writes one save in over this instance's own file.
//
// Refused while the game is running: the running server holds that file and would
// overwrite it at its next save. Other instances' saves are never touched -- the
// directory is shared, and deleting them would delete their worlds.
func (n *Node) replaceSave(name string, source io.Reader) error {
	if n.processRunning() {
		return fmt.Errorf("stop the server before replacing its save")
	}

	target := filepath.Join(n.savesDir(), filepath.Base(name))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}

	file, err := os.Create(target)
	if err != nil {
		return err
	}
	defer file.Close()

	if _, err := io.Copy(file, source); err != nil {
		return err
	}
	return file.Sync()
}

// Health is what the manager reads to answer "is this server working". It never
// touches RCON, so it still answers when the game is wedged -- which is exactly
// when the board needs to say something.
type Health struct {
	Instance    string `json:"instance"`
	Name        string `json:"name"`
	Running     bool   `json:"running"`
	Version     string `json:"version"`
	PID         int    `json:"pid,omitempty"`
	UptimeSec   int    `json:"uptime_seconds"`
	GamePort    int    `json:"game_port"`
	RCONPort    int    `json:"rcon_port"`
	Identified  bool   `json:"identified"`
	CacheAgeSec int    `json:"cache_age_seconds"`

	// The base game's own version, which the mod portal compares a release against
	// and which the settings page shows beside the server's.
	BaseModVersion string `json:"base_mod_version,omitempty"`

	// The mods actually on this node's disk, which is not the same as the set it was told
	// to run: a fetch that failed leaves the node holding the old build while its record
	// says the new one, and only the disk can tell the difference.
	InstalledMods []Mod `json:"installed_mods,omitempty"`
}

func (n *Node) health() Health {
	health := Health{
		Instance: n.instance,
		Name:     n.name,
		Version:  n.installedVersion(),
		GamePort: n.gamePort,
		RCONPort: n.rconPort,
	}

	n.mu.Lock()
	health.Running = n.cmd != nil
	health.Identified = n.identified
	if health.Running {
		health.PID = n.cmd.Process.Pid
		health.UptimeSec = int(time.Since(n.startedAt).Seconds())
	}
	n.mu.Unlock()

	if refreshed := n.state.snapshot().RefreshedAt; !refreshed.IsZero() {
		health.CacheAgeSec = int(time.Since(refreshed).Seconds())
	}

	health.BaseModVersion = n.baseModVersion()

	health.InstalledMods = n.installedMods()

	return health
}

// installedMods reads the zips in the mods directory, name and version from the file name
// the game itself uses.
func (n *Node) installedMods() []Mod {
	matches, err := filepath.Glob(filepath.Join(n.modsDir(), "*.zip"))
	if err != nil {
		return nil
	}

	out := make([]Mod, 0, len(matches))
	for _, match := range matches {
		name, version := splitModFileName(filepath.Base(match))
		out = append(out, Mod{Name: name, Version: version})
	}
	return out
}

// baseModVersion reads the version out of the base mod's own info.json, which is
// what ships with the build this node fetched.
func (n *Node) baseModVersion() string {
	raw, err := os.ReadFile(filepath.Join(n.dir, "data", "base", "info.json"))
	if err != nil {
		return ""
	}

	var info struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return ""
	}

	return info.Version
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
