package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/converter"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// Converting a save: one world in, a fleet out.
//
// A save made for one server holds the whole system -- every planet, every platform, one
// player's worth of everything. The fleet is six servers with one surface each, so a save
// handed to six of them has to be cut down to six single-surface saves, plus the facts
// that make them a fleet.
//
// It runs one server at a time, and that is not tidiness: each one loads the whole save to
// cut it down, and six of those at once is six copies of the same world in memory.

type convertResult struct {
	Name     string              `json:"name"`
	Servers  map[string]string   `json:"servers"`
	Surfaces map[string][]string `json:"surfaces,omitempty"`

	Emptied map[string]map[string]int `json:"emptied,omitempty"`
}

// ConvertSaveHandler takes an uploaded save and writes the fleet's version of it.
func ConvertSaveHandler(w http.ResponseWriter, r *http.Request) {
	// A conversion puts a whole world through the manager's own game; running it beside a live
	// fleet is how the host runs out of memory. The manager's own board answers this, so a
	// fleet whose containers are gone does not make the request wait on calls that cannot
	// connect -- and the conversion itself needs no node.
	if id := firstRunningHosted(); id != "" {
		fail(w, http.StatusConflict, "%s is running; stop the fleet before converting", id)
		return
	}

	// And it holds the watchdog off for its whole length, not the fixed window a fleet
	// operation normally gets: the servers are stopped on purpose while it runs, and a
	// watchdog that read that as a fault killed the fleet halfway through one.
	fleetOperation()
	holdWatchdogFor(6 * time.Hour)
	defer holdWatchdogFor(watchdogQuiet)
	name, save, err := readUploadedSave(r)
	if err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}

	// A conversion never starts the fleet. The manager converts in its own Factorio and the
	// six nodes stay stopped throughout; starting them is the owner's decision, from an
	// archive they have chosen. Starting all six here put a full save on every server at
	// once, which is exactly the thing that takes the host down.
	conversion.start(name, len(registry.Hosted()))

	result, err := convertSave(name, save)
	conversion.finish(err)
	if errors.Is(err, converter.ErrCancelled) {
		// Stopped on purpose. Answering with an error would have the page report a fault
		// where the owner simply changed their mind.
		WriteResponse(w, map[string]any{"cancelled": true, "save": name})
		return
	}
	if err != nil {
		fail(w, http.StatusBadGateway, "%s", err)
		return
	}

	WriteResponse(w, result)
}

// readUploadedSave takes the one file an upload carries and keeps it in the manager's own
// directory until the conversion has used it.
func readUploadedSave(r *http.Request) (string, []byte, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return "", nil, fmt.Errorf("cannot read the upload: %w", err)
	}

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, fmt.Errorf("cannot read the upload: %w", err)
		}

		if part.FormName() != "savefile" {
			part.Close()
			continue
		}

		name := strings.TrimSuffix(filepath.Base(part.FileName()), ".zip")
		raw, err := io.ReadAll(part)
		part.Close()
		if err != nil {
			return "", nil, fmt.Errorf("cannot read the uploaded save: %w", err)
		}
		if len(raw) == 0 {
			return "", nil, fmt.Errorf("the uploaded save is empty")
		}

		return name, raw, nil
	}

	return "", nil, fmt.Errorf("no save file in the upload")
}

// coreServers is the split world: the planets and the space server. A custom instance is a
// world of its own, with its own controls, and is not part of a conversion.
func coreServers() []nodes.Node {
	out := []nodes.Node{}
	for _, node := range registry.Hosted() {
		if node.Kind == "planet" || node.Kind == "space" {
			out = append(out, node)
		}
	}
	return out
}

// convertSave walks the servers one at a time, and what a server is left holding is what
// the fleet wants it to hold.
func convertSave(name string, save []byte) (*convertResult, error) {
	result := &convertResult{
		Name:     name,
		Servers:  map[string]string{},
		Surfaces: map[string][]string{},
		Emptied:  map[string]map[string]int{},
	}

	// The manager converts in its own Factorio. The nodes are only the place the fleet's
	// mods live; they are read once, never started, and their games stay down throughout.
	modArchive, err := fleetModArchive()
	if err != nil {
		return nil, err
	}
	converterZip, err := os.ReadFile(converterZip())
	if err != nil {
		return nil, fmt.Errorf("the converter is not in the image: %w", err)
	}

	// The manager's own game, on the fleet's version. A first run on a newly chosen version
	// downloads it here, which is why this is on the job's step log.
	conversion.step("preparing the manager's own Factorio")
	gameDir, err := managerFactorioDir()
	if err != nil {
		return nil, err
	}

	// The split world is the core fleet and is what gets converted. An internal custom
	// instance is a world of its own: its own newest save goes into the archive as it is,
	// so loading the archive brings that world back too.
	servers := registry.Hosted()
	core := coreServers()

	planetIDs := []string{}
	for _, node := range core {
		if node.ID != "space" && node.ID != "nauvis" {
			planetIDs = append(planetIDs, node.ID)
		}
	}

	// The base is what the space conversion derives from, so it has to carry the fleet's
	// real platforms. A planet's own conversion drops them again: a planet holds copies
	// made at runtime, not the real platforms.
	planetIDs = append(planetIDs, "__platforms__")

	// The slow part is nauvis: it cannot be deleted, so it is taken apart entity by entity.
	// Do that once, into a base with nauvis gone, and derive the other planets from it.
	conversion.step("making the nauvisless save")
	base, _, err := convertLocal("nauvisless", save, planetIDs, modArchive, converterZip, gameDir)
	if err != nil {
		return nil, fmt.Errorf("the nauvisless save failed: %w", err)
	}
	log.Printf("convert: nauvisless base built (%d bytes)", len(base))

	stripped := map[string][]byte{}
	measurements := map[string]map[string]any{}

	for i, node := range core {
		if conversion.cancelled() {
			return nil, fmt.Errorf("cancelled")
		}

		conversion.at(node.ID, "", "converting", i+1, 0, 0)

		// What this server keeps is decided by what it is, not by its id happening to match
		// a surface name. The space server holds no planet at all.
		source, keep := save, []string{}
		if node.Kind == "planet" {
			keep = []string{node.ID}
		}
		if node.Kind == "space" {
			// The space save is the one that keeps the real platforms. The sentinel tells the
			// converter to keep every platform surface; the connectors are added on top.
			keep = []string{"__platforms__"}
		}
		if node.ID != "nauvis" {
			source = base
		}

		out, measured, err := convertLocal(node.ID, source, keep, modArchive, converterZip, gameDir)
		if err != nil {
			log.Printf("convert: %s: %v", node.ID, err)
			result.Servers[node.ID] = err.Error()
			continue
		}

		stripped[node.ID] = out
		measurements[node.ID] = measured
		result.Servers[node.ID] = "ok"
		conversion.converted(node.ID, int64(len(out)))
	}

	var failed []string
	for _, node := range core {
		if result.Servers[node.ID] != "ok" {
			failed = append(failed, node.ID+": "+result.Servers[node.ID])
		}
	}
	if len(failed) > 0 {
		sort.Strings(failed)
		return nil, fmt.Errorf("no archive written, %d of %d servers did not convert: %s",
			len(failed), len(core), strings.Join(failed, "; "))
	}
	if len(stripped) == 0 {
		return nil, fmt.Errorf("no server could take the save")
	}

	// Custom instances are not converted from the uploaded world; they are their own
	// worlds. Their current saves travel with the archive unchanged, so a load restores
	// them instead of losing them.
	extras := map[string][]byte{}
	for _, node := range servers {
		if node.Kind != "custom" || conversion.cancelled() {
			continue
		}

		conversion.step("keeping %s's own world", node.ID)
		entry, err := newestSave(node)
		if err != nil {
			log.Printf("convert: %s has no save to keep: %v", node.ID, err)
			result.Servers[node.ID] = "no save yet"
			continue
		}

		response, err := registry.Stream(node, "/saves/"+entry.Name, nodes.WriteTimeout)
		if err != nil {
			log.Printf("convert: %s unreachable for its save: %v", node.ID, err)
			result.Servers[node.ID] = err.Error()
			continue
		}

		raw, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			result.Servers[node.ID] = err.Error()
			continue
		}

		extras[node.ID] = raw
		result.Servers[node.ID] = "kept its own world"
		conversion.converted(node.ID, int64(len(raw)))
	}

	path, err := writeConvertedArchive(name, stripped, measurements, extras, servers)
	if err != nil {
		return nil, err
	}

	log.Printf("convert: wrote %s", path)
	return result, nil
}

// convertLocal runs one conversion in the manager's own instance. bg is nil: the runner
// holds the sequence and reports through the job's step log.
func convertLocal(name string, save []byte, keep []string, modArchive, converterZip []byte, gameDir string) ([]byte, map[string]any, error) {
	conversion.step("starting the manager's own Factorio for %s", name)

	result, err := converter.Run(context.Background(), converter.Config{
		FactorioDir:  gameDir,
		WorkDir:      filepath.Join(statePath("converter")),
		Save:         save,
		SaveName:     name + ".zip",
		Keep:         keep,
		ModArchive:   modArchive,
		ConverterZip: converterZip,
		Progress:     func(format string, args ...any) { conversion.step(format, args...) },
		Cancelled:    conversion.cancelled,
	})
	if err != nil {
		return nil, nil, err
	}

	return result.Save, map[string]any{
		"rss_mib": result.RSSMiB, "peak_mib": result.PeakMiB, "ups": result.UPS,
	}, nil
}

// fleetModArchive is every mod the fleet runs, as one zip of zips.
//
// It comes out of the manager's own directory. The manager is what decides the set, so it is
// what holds the files; nodes are stateless and are given their mods, they do not own them.
// A node is asked exactly once, to seed a manager that has never held any, and never again.
func fleetModArchive() ([]byte, error) {
	dir := activeProfile().ModsDir

	// Seeding is decided by the fleet's mods, not by the directory being non-empty: the
	// connector is drawn into this same directory on every manager start, so "is anything
	// here" is true before a manager that has never held the fleet's mods has been filled.
	// Asking that question made a conversion run with one mod in it.
	seeded := false
	if names, err := modZips(dir); err == nil {
		for _, name := range names {
			if !strings.HasPrefix(name, connectorMod+"_") {
				seeded = true
				break
			}
		}
	}
	if !seeded {
		// A seed is a convenience for a manager that has never held the fleet's mods, not a
		// dependency: the manager is the owner of the set, and a manager that already holds
		// one converts with it whether or not a node answers. A node that cannot hand it over
		// is a log line, and the conversion goes ahead with what is on disk.
		if err := seedModArchive(dir); err != nil {
			log.Printf("mods: %v; converting with what the manager holds", err)
		}
	}

	names, err := modZips(dir)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("the manager holds no mods")
	}

	buffer := &bytes.Buffer{}
	archive := zip.NewWriter(buffer)
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()}
		entry, err := archive.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if _, err := entry.Write(raw); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// modZips is the mods the manager holds, in a stable order.
func modZips(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".zip") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// seedModArchive fills the manager's directory from a node, once. After it, converting needs
// no node at all.
func seedModArchive(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	for _, node := range registry.Hosted() {
		response, err := registry.Stream(node, "/mods/archive", nodes.ReadTimeout)
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || len(raw) == 0 {
			continue
		}

		reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			continue
		}

		kept := 0
		for _, file := range reader.File {
			if !strings.HasSuffix(file.Name, ".zip") {
				continue
			}
			handle, err := file.Open()
			if err != nil {
				continue
			}
			body, err := io.ReadAll(handle)
			handle.Close()
			if err != nil {
				continue
			}
			if err := os.WriteFile(filepath.Join(dir, filepath.Base(file.Name)), body, 0o644); err != nil {
				continue
			}
			kept++
		}

		if kept > 0 {
			log.Printf("mods: took %d mods from %s into the manager's own set", kept, node.ID)
			return nil
		}
	}

	return fmt.Errorf("the manager holds no mods and no node could hand them over")
}

func waitForLoaded(node nodes.Node, limit time.Duration) bool {
	deadline := time.Now().Add(limit)

	for time.Now().Before(deadline) {
		if health, err := registry.Health(node); err == nil && health.Running && health.Identified {
			return true
		}
		time.Sleep(5 * time.Second)
	}

	return false
}

// writeConvertedArchive writes the six stripped saves and the facts about them, named after
// the save they came from.
func writeConvertedArchive(name string, stripped map[string][]byte, measurements map[string]map[string]any, extras map[string][]byte, servers []nodes.Node) (string, error) {
	path := filepath.Join(fleetSavesDir(), name+"_converted.zip")

	file, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	archive := zip.NewWriter(file)
	written := map[string]bool{}

	writeWorld := func(id string, raw []byte) error {
		header := &zip.FileHeader{Name: id + ".zip", Method: zip.Deflate, Modified: time.Now()}
		entry, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err := entry.Write(raw); err != nil {
			return err
		}
		written[id] = true
		return nil
	}

	for id, raw := range stripped {
		if err := writeWorld(id, raw); err != nil {
			archive.Close()
			return "", err
		}
	}

	// The custom worlds travel as they were taken.
	customIDs := make([]string, 0, len(extras))
	for id := range extras {
		customIDs = append(customIDs, id)
	}
	sort.Strings(customIDs)
	for _, id := range customIDs {
		if err := writeWorld(id, extras[id]); err != nil {
			archive.Close()
			return "", err
		}
	}

	// The same facts a taken save carries: which servers, which mods, which builds. The
	// bodies come with the world being loaded, not with a conversion.
	// A converted world has no record of where anybody was standing, and the archive is what
	// the manager believes when it loads one -- so an empty map here would wipe that knowledge
	// and drop players somewhere that is not theirs. Everybody is parked on nauvis instead: it
	// exists on exactly one server, so a body left there is always reachable.
	bodies := map[string]string{}
	bodyMu.RLock()
	for player := range body {
		bodies[player] = "nauvis"
	}
	bodyMu.RUnlock()

	facts := fleetFacts{
		CreatedAt:       time.Now().UTC(),
		Topology:        servers,
		FactorioVersion: currentFleetVersion(),
		Bodies:          bodies,
		Mods:            loadModSet().Mods,
		Versions:        map[string]string{},
		Worlds:          worldsFor(servers, written),
	}
	facts.ServerSettings, facts.GameSettings = settingsSnapshot()
	facts.Speeds = storedSpeedsFor(servers)
	for _, node := range servers {
		if written[node.ID] {
			facts.Versions[node.ID] = currentFleetVersion()
		}
	}

	entry, err := archive.Create("fleet.json")
	if err != nil {
		archive.Close()
		return "", err
	}
	encoded, err := json.MarshalIndent(facts, "", "  ")
	if err != nil {
		archive.Close()
		return "", err
	}
	if _, err := entry.Write(encoded); err != nil {
		archive.Close()
		return "", err
	}

	// What the fleet will cost to run, per planet and in total. The archive already holds the
	// worlds, so the facts about loading them belong beside them: this is what the page shows
	// when somebody picks a save to load.
	total := 0.0
	for _, measured := range measurements {
		if rss, ok := measured["rss_mib"].(float64); ok {
			total += rss
		}
	}
	metadata := map[string]any{
		"created_at":             time.Now().UTC(),
		"planets":                measurements,
		"total_expected_ram_mib": total,
	}

	// The speeds the world is kept at travel in here, so loading it puts them back.
	if speeds := speedsFor(measurements); len(speeds) > 0 {
		metadata["speeds"] = speeds
	}
	encodedMetadata, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		archive.Close()
		return "", err
	}
	entry, err = archive.Create("metadata.json")
	if err != nil {
		archive.Close()
		return "", err
	}
	if _, err := entry.Write(encodedMetadata); err != nil {
		archive.Close()
		return "", err
	}

	if err := archive.Close(); err != nil {
		return "", err
	}

	return path, nil
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "..."
}

func ensureRunning(node nodes.Node) error {
	for attempt := 1; attempt <= 3; attempt++ {
		if health, err := registry.Health(node); err == nil && health.Running && health.Identified {
			return nil
		}

		version := node.Version
		if version == "" {
			version = currentFleetVersion()
		}
		startPayload := map[string]string{}
		if version != "" {
			startPayload["version"] = version
		}

		// Refused when one is already running, which is a state this is happy to find.
		if err := registry.Post(node, "/start", startPayload, nil, nodes.LifecycleTimeout); err != nil {
			log.Printf("convert: %s could not be started (attempt %d): %v", node.ID, attempt, err)
		}

		deadline := time.Now().Add(20 * time.Minute)
		for time.Now().Before(deadline) {
			if health, err := registry.Health(node); err == nil && health.Running && health.Identified {
				return nil
			}
			time.Sleep(3 * time.Second)
		}
	}

	return fmt.Errorf("%s never came up", node.ID)
}

// retryPost asks a few times. A game that has just had a world cut out of it is busy, and
// "connection refused" from a server that is working on something else is not a failure.
func retryPost(node nodes.Node, path string, payload any) error {
	var err error
	for attempt := 1; attempt <= 6; attempt++ {
		if err = registry.Post(node, path, payload, nil, nodes.LifecycleTimeout); err == nil {
			return nil
		}
		log.Printf("convert: %s %s attempt %d: %v", node.ID, path, attempt, err)
		time.Sleep(10 * time.Second)
	}

	return err
}

// firstReachableExcept is the node a base build runs on: any server that is there and is not
// the one being skipped. Space is skipped because its save is the base's product, not its
// source.
func firstReachableExcept(list []nodes.Node, skip string) (nodes.Node, bool) {
	for _, node := range list {
		if node.ID == skip {
			continue
		}
		if isReachable(node.ID) {
			return node, true
		}
	}
	return nodes.Node{}, false
}
