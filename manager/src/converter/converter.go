// Package converter runs a fleet conversion in the manager's own Factorio.
//
// The nodes are never part of it: they are not started, not asked for anything, and their
// games stay down for the whole job. The manager owns the instance, its RCON, and the
// sequence, which is what makes a conversion reportable and stoppable here.
package converter

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	rconTypeResponse = 0
	rconTypeCommand  = 2
	rconTypeAuth     = 3

	rconFirstTimeout = 15 * time.Second
	rconQuietWindow  = 600 * time.Millisecond
)

// errCancelled is not a failure: the owner asked for the job to stop, and a stop is reported
// as a stop rather than as something going wrong.
var ErrCancelled = errors.New("cancelled")

// Config is one conversion: the world, what to keep, the mods to run it with, and where the
// manager's own Factorio lives.
type Config struct {
	FactorioDir  string
	WorkDir      string
	Save         []byte
	SaveName     string
	Keep         []string
	ModArchive   []byte // every mod the fleet runs, as one zip of zips
	ConverterZip []byte // the private converter
	// Measure only: load the world, set the speed, audit it and take its numbers, then
	// leave. Used by the soft launch to re-measure saves that already exist, where there is
	// nothing to convert and the point is what the world costs at normal speed.
	Measure   bool
	Progress  func(format string, args ...any)
	Cancelled func() bool
}

// Result is the converted world and what it cost.
type Result struct {
	Save    []byte
	RSSMiB  float64
	PeakMiB float64
	UPS     float64
}

// Run converts one save, start to finish, in the manager's own instance.
func Run(ctx context.Context, cfg Config) (Result, error) {
	work := cfg.WorkDir
	for _, dir := range []string{"mods", "saves", "config"} {
		path := filepath.Join(work, dir)
		if err := os.RemoveAll(path); err != nil {
			return Result{}, err
		}
		if err := os.MkdirAll(path, 0o755); err != nil {
			return Result{}, err
		}
	}

	mods, err := installMods(work, cfg.ModArchive, cfg.ConverterZip)
	if err != nil {
		return Result{}, err
	}
	cfg.Progress("loaded %d mods into the conversion instance", mods)

	if err := writeSettings(work); err != nil {
		return Result{}, err
	}

	savePath := filepath.Join(work, "saves", cfg.SaveName)
	if err := os.WriteFile(savePath, cfg.Save, 0o644); err != nil {
		return Result{}, err
	}

	port, err := freePort()
	if err != nil {
		return Result{}, err
	}
	password := "converter-" + strconv.Itoa(os.Getpid())

	cfg.Progress("starting the manager's own Factorio on port %d", port)
	cmd := exec.CommandContext(ctx, filepath.Join(cfg.FactorioDir, "bin", "x64", "factorio"),
		"--server-settings", filepath.Join(work, "config", "server-settings.json"),
		// The instance reads its mods from its write path unless it is told otherwise, so
		// the workspace has to be named: without this the fleet's mods -- and the converter
		// -- are never loaded, and the save is opened without the mods it was made with.
		"--mod-directory", filepath.Join(work, "mods"),
		"--port", "0", "--bind", "127.0.0.1",
		"--rcon-port", strconv.Itoa(port), "--rcon-password", password,
		"--start-server", savePath)
	cmd.Dir = cfg.FactorioDir
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("could not start the conversion instance: %w", err)
	}

	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	defer stop()

	rcon, err := dialRcon(port, password, 10*time.Minute, cfg.Cancelled)
	if err != nil {
		return Result{}, err
	}
	defer rcon.close()

	cfg.Progress("conversion instance ready")

	// Every launch is put on a 1x clock, and held there: see forceSpeed.
	if err := forceSpeed(rcon, cfg, "at launch"); err != nil {
		return Result{}, err
	}

	if cfg.Cancelled != nil && cfg.Cancelled() {
		cfg.Progress("cancelled; stopping the instance")
		return Result{}, ErrCancelled
	}

	if !cfg.Measure {
		// And again around the job itself, so the speed the strip actually ran at is on the
		// record rather than assumed from the one reading at launch.
		if err := forceSpeed(rcon, cfg, "before converting"); err != nil {
			return Result{}, err
		}

		if _, err := rcon.call("server-connector-converter", "start", cfg.Keep); err != nil {
			return Result{}, err
		}

		if err := forceSpeed(rcon, cfg, "while converting"); err != nil {
			return Result{}, err
		}

		lastSurface := ""
		for {
			if cfg.Cancelled != nil && cfg.Cancelled() {
				cfg.Progress("cancelled; stopping the instance")
				return Result{}, fmt.Errorf("cancelled")
			}

			status, err := rcon.call("server-connector-converter", "status")
			if err != nil {
				time.Sleep(2 * time.Second)
				continue
			}

			if surface, _ := status["surface"].(string); surface != "" && surface != lastSurface {
				lastSurface = surface
				cfg.Progress("deleting %s, detected %.0f entities", surface, number(status["total"]))
			}
			if entities, ok := status["entities"].(float64); ok {
				cfg.Progress("deleting %.0f/%.0f entities (%.2f%%)",
					entities, number(status["total"]), number(status["percent"]))
			}
			if done, _ := status["done"].(bool); done {
				break
			}
			time.Sleep(3 * time.Second)
		}
	}

	// And once more immediately before the numbers are taken: that is the reading that has
	// to be true, whether this is a conversion being measured or a re-measurement.
	if err := forceSpeed(rcon, cfg, "before measuring"); err != nil {
		return Result{}, err
	}

	// The soft launch's check, before anything is saved: a converted world carries one planet
	// per server and the fleet's platforms, and nothing else. Every surface is named with
	// what is on it, and one that still carries entities or chunks fails the conversion
	// rather than being written into an archive as if it were clean.
	if err := verify(rcon, cfg); err != nil {
		return Result{}, err
	}

	result := measure(cmd.Process.Pid, rcon, cfg)

	// The soft launch measures a world it did not change, so it leaves without saving and
	// the archive it came from is untouched.
	if cfg.Measure {
		cfg.Progress("measured; leaving the world as it is")
		_, _ = rcon.command("/quit")
		_ = waitExit(cmd, 2*time.Minute)
		return result, nil
	}

	cfg.Progress("saving the converted world")
	if _, err := rcon.command("/save"); err != nil {
		return result, fmt.Errorf("could not save: %w", err)
	}
	time.Sleep(2 * time.Second)
	_, _ = rcon.command("/quit")
	_ = waitExit(cmd, 2*time.Minute)

	result.Save, err = os.ReadFile(savePath)
	if err != nil {
		return result, fmt.Errorf("could not read the converted save: %w", err)
	}
	return result, nil
}

// installMods unpacks the fleet's mods and the private converter into the workspace and
// writes the enabled list.
func installMods(work string, archive, converter []byte) (int, error) {
	modsDir := filepath.Join(work, "mods")
	names := []string{}

	if len(archive) > 0 {
		reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return 0, fmt.Errorf("the mod archive is not a zip: %w", err)
		}
		for _, file := range reader.File {
			if !strings.HasSuffix(file.Name, ".zip") {
				continue
			}
			handle, err := file.Open()
			if err != nil {
				return 0, err
			}
			raw, err := io.ReadAll(handle)
			handle.Close()
			if err != nil {
				return 0, err
			}
			name := filepath.Base(file.Name)
			if err := os.WriteFile(filepath.Join(modsDir, name), raw, 0o644); err != nil {
				return 0, err
			}
			names = append(names, strings.TrimSuffix(name, ".zip"))
		}
	}

	if len(converter) > 0 {
		name := "server-connector-converter_0.1.0.zip"
		if err := os.WriteFile(filepath.Join(modsDir, name), converter, 0o644); err != nil {
			return 0, err
		}
		names = append(names, strings.TrimSuffix(name, ".zip"))
	}

	enabled := []map[string]any{}
	for _, name := range []string{"base", "elevated-rails", "quality", "recycler", "space-age"} {
		enabled = append(enabled, map[string]any{"name": name, "enabled": true})
	}
	for _, name := range names {
		enabled = append(enabled, map[string]any{"name": stripVersion(name), "enabled": true})
	}

	encoded, _ := json.MarshalIndent(map[string]any{"mods": enabled}, "", "  ")
	if err := os.WriteFile(filepath.Join(modsDir, "mod-list.json"), encoded, 0o644); err != nil {
		return 0, err
	}
	return len(names), nil
}

func stripVersion(name string) string {
	if cut := strings.LastIndex(name, "_"); cut > 0 {
		return name[:cut]
	}
	return name
}

func writeSettings(work string) error {
	settings := map[string]any{
		"name": "conversion", "description": "manager-owned conversion", "tags": []string{},
		"max_players": 0, "visibility": map[string]any{"public": false, "lan": false},
		"username": "", "password": "", "token": "", "game_password": "",
		"require_user_verification": false, "allow_commands": "true",
		"autosave_interval": 0, "autosave_slots": 1, "afk_autokick_interval": 0,
		"auto_pause": false, "only_admins_can_pause_the_game": false,
		"autosave_only_on_server": true, "non_blocking_saving": false,
	}
	encoded, _ := json.MarshalIndent(settings, "", "  ")
	return os.WriteFile(filepath.Join(work, "config", "server-settings.json"), encoded, 0o644)
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

func measure(pid int, rcon *rconConn, cfg Config) Result {
	var result Result

	if raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			switch {
			case strings.HasPrefix(line, "VmRSS:"):
				result.RSSMiB = kilobytes(line)
			case strings.HasPrefix(line, "VmHWM:"):
				result.PeakMiB = kilobytes(line)
			}
		}
	}

	first, err := rcon.report()
	if err != nil {
		return result
	}
	started := time.Now()
	time.Sleep(3 * time.Second)
	second, err := rcon.report()
	if err != nil {
		return result
	}

	// The window is timed, not assumed: the replies themselves take time, and dividing a
	// tick count by a nominal three seconds reports a speed the instance never ran at.
	window := time.Since(started).Seconds()
	ticks := number(second["tick"]) - number(first["tick"])
	if ticks <= 0 || window <= 0 {
		return result
	}

	result.UPS = ticks / window
	cfg.Progress("measured: %.0f UPS over %.2fs (%v ticks), target %.0f, paused=%v",
		result.UPS, window, ticks, number(second["ups_target"]), second["paused"])
	return result
}

// number reads a JSON number: encoding/json hands every one over as a float64.
func number(value any) float64 {
	parsed, _ := value.(float64)
	return parsed
}

// forceSpeed pins the simulation at 1x, and makes sure it stayed there.
//
// A world can come up at whatever speed it was left at, and a strip or a measurement taken
// on a clock that is not 1x is taken against the wrong clock. Setting it once is not enough:
// the value is read back a second later, and set again if something put it back.
func forceSpeed(rcon *rconConn, cfg Config, when string) error {
	for attempt := 1; attempt <= 5; attempt++ {
		if _, err := rcon.call("server-connector-converter", "speed", 1); err != nil {
			return err
		}

		time.Sleep(time.Second)

		answer, err := rcon.call("server-connector-converter", "speed")
		if err != nil {
			return err
		}

		speed := number(answer["speed"])
		paused, _ := answer["paused"].(bool)
		if speed == 1 {
			cfg.Progress("simulation speed is 1x (%s)", when)
			return nil
		}

		cfg.Progress("simulation speed is %.2f, not 1x (%s, paused=%v); setting it again (attempt %d)",
			speed, when, paused, attempt)
	}

	return fmt.Errorf("the simulation would not stay at 1x (%s): it is paused, and a paused "+
		"world ignores the speed it is given", when)
}

// verify counts what is on every surface and refuses a world that still carries something it
// was meant to lose.
func verify(rcon *rconConn, cfg Config) error {
	answer, err := rcon.call("server-connector-converter", "audit", cfg.Keep)
	if err != nil {
		cfg.Progress("could not audit the converted world: %v", err)
		return nil
	}

	entries, _ := answer["surfaces"].([]any)
	var leftovers []string

	for _, entry := range entries {
		surface, ok := entry.(map[string]any)
		if !ok {
			continue
		}

		name, _ := surface["name"].(string)
		entities := number(surface["entities"])
		chunks := number(surface["chunks"])
		platform, _ := surface["platform"].(bool)
		keep, _ := surface["keep"].(bool)

		switch {
		case platform && !keep:
			// A planet that is taken out is created again empty, so an empty planet is
			// correct. A platform is not: nothing puts one back, so a platform that is
			// still here is a leftover however little is on it.
			cfg.Progress("audit: %s (platform, should be gone) is still here, %.0f entities, %.0f chunks",
				name, entities, chunks)
			leftovers = append(leftovers, fmt.Sprintf("the platform %s is still there", name))
		case keep:
			cfg.Progress("audit: %s (kept) %.0f entities, %.0f chunks", name, entities, chunks)
		default:
			cfg.Progress("audit: %s (should be empty) %.0f entities, %.0f chunks",
				name, entities, chunks)
			if entities > 0 || chunks > 0 {
				leftovers = append(leftovers,
					fmt.Sprintf("%s still has %.0f entities and %.0f chunks", name, entities, chunks))
			}
		}
	}

	// A planet with no surface is its own kind of wrong: nobody can be moved onto it, and the
	// fleet expects every server to hold all of them.
	if missing, _ := answer["missing_planets"].(string); missing != "" {
		cfg.Progress("audit: these planets have no surface here: %s", missing)
		for _, name := range strings.Split(missing, ",") {
			if name != "" {
				leftovers = append(leftovers, "the planet "+name+" has no surface")
			}
		}
	}

	if len(leftovers) > 0 {
		// An audit changes nothing: it reports. Only a run that is going to write the world
		// out -- a conversion or a clean -- refuses to save one that is not clean, because it
		// would be archiving a world it knows is wrong.
		if cfg.Measure {
			cfg.Progress("audit: %d surface(s) do not belong here; an audit changes nothing, clean this save to repair it",
				len(leftovers))
			return nil
		}
		return fmt.Errorf("the converted world is not clean: %s", strings.Join(leftovers, "; "))
	}
	return nil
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

func waitExit(cmd *exec.Cmd, timeout time.Duration) bool {
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}
