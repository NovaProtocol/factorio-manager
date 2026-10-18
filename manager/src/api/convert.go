package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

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
	// A conversion is a world change on every server, and it starts each one on the converting
	// save. It runs only with the whole fleet stopped: a running server holds its own world in
	// memory and would write it back over the conversion.
	for _, node := range registry.List() {
		if health, err := registry.Health(node); err == nil && health.Running {
			fail(w, http.StatusConflict, "%s is running; stop the fleet before converting", node.ID)
			return
		}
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

	// Whatever happens next, the fleet is put back on its own worlds: a conversion stops all
	// six servers -- it has to, one at a time, to load a world -- and one that fails must not
	// leave them stopped. That is exactly what a 170MB save did.
	defer func() {
		go func() {
			time.Sleep(5 * time.Second)
			fleetAction("/start", map[string]string{}, nodes.LifecycleTimeout, false)
		}()
	}()

	conversion.start(name, len(registry.List()))

	result, err := convertSave(name, save)
	conversion.finish(err)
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

// convertSave walks the servers one at a time, and what a server is left holding is what
// the fleet wants it to hold.
func convertSave(name string, save []byte) (*convertResult, error) {
	result := &convertResult{
		Name:     name,
		Servers:  map[string]string{},
		Surfaces: map[string][]string{},
		Emptied:  map[string]map[string]int{},
	}

	stripped := map[string][]byte{}
	measurements := map[string]map[string]any{}

	// The slow part of a conversion is nauvis: it cannot be deleted, so it has to be taken
	// apart entity by entity and chunk by chunk, and that is the same work for every server
	// that does not keep it. Do it once, into a base with nauvis gone, and let the other
	// planets derive from that base -- deleting and re-creating the planets they do not keep
	// is instant. The nauvis server itself comes from the original, which already has it.
	planetIDs := []string{}
	for _, node := range registry.List() {
		if node.ID != "space" && node.ID != "nauvis" {
			planetIDs = append(planetIDs, node.ID)
		}
	}

	var base []byte
	if len(planetIDs) > 0 {
		if anchor, found := firstReachableExcept(registry.List(), "space"); found {
			conversion.at(anchor.ID, "", "base", 0, 0, 0)
			log.Printf("convert: building the nauvisless base on %s", anchor.ID)

			if err := installConverter(anchor); err != nil {
				return nil, fmt.Errorf("could not install the converter on %s: %w", anchor.ID, err)
			}
			out, _, err := convertOnOne(anchor, name, save, planetIDs)
			restoreMods(anchor)
			if err != nil {
				return nil, fmt.Errorf("the base build on %s failed: %w", anchor.ID, err)
			}
			base = out
			log.Printf("convert: base built on %s (%d bytes)", anchor.ID, len(base))
		}
	}

	for i, node := range registry.List() {
		if !isReachable(node.ID) {
			result.Servers[node.ID] = "unreachable"
			continue
		}

		if conversion.cancelled() {
			return nil, fmt.Errorf("cancelled")
		}

		// Said out loud while it runs: a conversion is tens of minutes per server and the
		// page has to be able to say which one, and which are done.
		conversion.at(node.ID, "", "converting", i+1, 0, 0)
		log.Printf("convert: %s is being converted", node.ID)

		// The converter has to be on the node before it can be asked to cut anything down.
		// It is installed for the length of this server's conversion and removed after, so
		// nothing about a conversion outlives it.
		if err := installConverter(node); err != nil {
			log.Printf("convert: %s: %v", node.ID, err)
			result.Servers[node.ID] = err.Error()
			continue
		}

		// Which world this server starts from, and what it keeps. A space server keeps no
		// planet -- only its platforms, which the converter always leaves alone.
		source, keep := save, []string{node.ID}
		if node.ID == "space" {
			source, keep = base, []string{}
		} else if node.ID != "nauvis" && base != nil {
			source = base
		}
		if source == nil {
			restoreMods(node)
			result.Servers[node.ID] = "no base to derive from"
			continue
		}

		out, measured, err := convertOnOne(node, name, source, keep)
		restoreMods(node)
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

	// Every server or none. A partial archive is worse than a failure: it looks like a
	// conversion, it loads, and what is missing is discovered in a game. One is what a
	// 170MB save produced tonight, with three of the six missing and the other three not
	// stripped at all.
	var failed []string
	for _, node := range registry.List() {
		if result.Servers[node.ID] != "ok" {
			failed = append(failed, node.ID+": "+result.Servers[node.ID])
		}
	}
	if len(failed) > 0 {
		sort.Strings(failed)
		return nil, fmt.Errorf("no archive written, %d of %d servers did not convert: %s",
			len(failed), len(registry.List()), strings.Join(failed, "; "))
	}
	if len(stripped) == 0 {
		return nil, fmt.Errorf("no server could take the save")
	}

	// The fleet is put back on its own worlds. Converting is done on stopped servers and
	// leaves them stopped, and a world nobody can join is not what anybody asked for.
	go func() {
		fleetAction("/start", map[string]string{}, nodes.LifecycleTimeout, false)
	}()

	path, err := writeConvertedArchive(name, stripped, measurements)
	if err != nil {
		return nil, err
	}

	log.Printf("convert: wrote %s", path)
	return result, nil
}

// convertOnOne gives one server the save, cuts it down to what that server keeps, and takes
// the result back.
//
// The order matters. The save is written to the server first, because starting on it is the
// only way to have the game in a state where its surfaces can be deleted. It is paused
// before that happens -- commands still work while paused, and a world that is halfway
// through cutting itself down should not also be running -- and saved on the way out, so
// what comes back is the world as this server now has it.
func convertOnOne(node nodes.Node, name string, save []byte, keep []string) ([]byte, map[string]any, error) {
	// The manager owns the sequence; the node only runs Factorio. The save is placed under a
	// name of its own -- an upload called nauvis.zip would otherwise land on top of the nauvis
	// server's own world -- the manager starts the server on it, drives the converter, then
	// saves, stops and reads the result back.
	fileName := name + "-converting.zip"

	if err := registry.Put(node, "/saves/"+fileName, strings.NewReader(string(save)), nil, nodes.WriteTimeout); err != nil {
		return nil, nil, fmt.Errorf("could not place the save: %w", err)
	}

	defer func() {
		if err := registry.Delete(node, "/saves/"+fileName, nodes.WriteTimeout); err != nil {
			log.Printf("convert: %s still holds %s: %v", node.ID, fileName, err)
		}
	}()

	// The manager spawns the instance. The node has no say in it, which is what makes the
	// start visible here and stoppable here.
	conversion.step("spawning %s", node.ID)
	if err := registry.Post(node, "/start", map[string]string{}, nil, nodes.LifecycleTimeout); err != nil {
		return nil, nil, fmt.Errorf("could not start %s: %w", node.ID, err)
	}
	if !waitForLoaded(node, 45*time.Minute) {
		return nil, nil, fmt.Errorf("%s did not come up on %s", node.ID, fileName)
	}

	conversion.step("converting %s (keeping %s)", node.ID, strings.Join(keep, ", "))
	if _, err := converterCall(node, "start", keep); err != nil {
		return nil, nil, fmt.Errorf("the converter refused the job: %w", err)
	}

	last := ""
	for {
		status, err := converterCall(node, "status")
		if err != nil {
			log.Printf("convert: %s status: %v", node.ID, err)
		} else {
			if surface, ok := status["surface"].(string); ok && surface != "" && surface != last {
				conversion.step("%s: destroying %s", node.ID, surface)
				last = surface
			}
			if done, _ := status["done"].(bool); done {
				break
			}
		}

		if conversion.cancelled() {
			// Stopped without saving: half a world is not a world anybody should keep.
			_ = registry.Post(node, "/kill", map[string]string{}, nil, nodes.WriteTimeout)
			return nil, nil, fmt.Errorf("cancelled")
		}
		time.Sleep(5 * time.Second)
	}

	measured := measureLoaded(node)

	conversion.step("saving and stopping %s", node.ID)
	if err := registry.Post(node, "/stop", map[string]string{}, nil, nodes.LifecycleTimeout); err != nil {
		return nil, measured, fmt.Errorf("could not stop %s: %w", node.ID, err)
	}

	response, err := registry.Stream(node, "/saves/"+fileName, nodes.WriteTimeout)
	if err != nil {
		return nil, measured, fmt.Errorf("could not read the converted save back: %w", err)
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(response.Body)
	return raw, measured, err
}

const converterModName = "server-connector-converter"

// converterCall asks the private converter something through the node's generic call route.
// The node is only the way into the game; which mod is asked, and in what order, is the
// manager's.
func converterCall(node nodes.Node, fn string, args ...any) (map[string]any, error) {
	var envelope struct {
		Output string `json:"output"`
	}
	if err := registry.Post(node, "/call", map[string]any{
		"mod": converterModName, "fn": fn, "args": args,
	}, &envelope, nodes.LifecycleTimeout); err != nil {
		return nil, err
	}

	// The node's RCON stream is shared with its own housekeeping, so a reply can arrive with a
	// line or two of somebody else's answer in front of it. Take the last line that parses as
	// an object rather than insisting the whole reply is one JSON document.
	var answer map[string]any
	for _, line := range strings.Split(strings.TrimSpace(envelope.Output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var candidate map[string]any
		if err := json.Unmarshal([]byte(line), &candidate); err == nil {
			answer = candidate
		}
	}
	if answer == nil {
		return nil, fmt.Errorf("the converter answered %q, which is not readable", envelope.Output)
	}
	return answer, nil
}

// measureLoaded reads what the stripped world is costing: RSS, peak and the UPS the node
// measured between two housekeeping passes, with the game idle after the conversion.
func measureLoaded(node nodes.Node) map[string]any {
	time.Sleep(4 * time.Second)

	response, err := registry.Stream(node, "/state", nodes.ReadTimeout)
	if err != nil {
		return map[string]any{}
	}
	defer response.Body.Close()

	var state struct {
		Telemetry *struct {
			UPS     float64 `json:"ups"`
			RSSMiB  float64 `json:"rss_mib"`
			PeakMiB float64 `json:"peak_mib"`
		} `json:"telemetry"`
	}
	if err := json.NewDecoder(response.Body).Decode(&state); err != nil || state.Telemetry == nil {
		return map[string]any{}
	}

	return map[string]any{
		"rss_mib":  state.Telemetry.RSSMiB,
		"peak_mib": state.Telemetry.PeakMiB,
		"ups":      state.Telemetry.UPS,
	}
}

// installConverter puts the private converter on a node and makes it part of the set for the
// length of a conversion. The zip goes on disk first -- applyMods leaves a version already
// there alone -- and then the set that includes it is pushed.
func installConverter(node nodes.Node) error {
	raw, err := os.ReadFile(converterZip())
	if err != nil {
		return fmt.Errorf("the converter is not in the image: %w", err)
	}

	name := converterMod + "_" + converterVersion + ".zip"
	if err := registry.Put(node, "/files/mods/"+name, bytes.NewReader(raw), nil, nodes.WriteTimeout); err != nil {
		return fmt.Errorf("could not place the converter: %w", err)
	}

	set := conversionModSet()
	if err := registry.Post(node, "/mods", map[string]any{"mods": set.Mods}, nil, nodes.LifecycleTimeout); err != nil {
		return fmt.Errorf("could not apply the conversion mod set: %w", err)
	}
	return nil
}

// restoreMods puts the fleet's real set back and removes the converter, so the node ends up
// exactly as it was: the production mod set, with no conversion machinery in it.
func restoreMods(node nodes.Node) {
	set := loadModSet()
	if err := registry.Post(node, "/mods", map[string]any{"mods": set.Mods}, nil, nodes.LifecycleTimeout); err != nil {
		log.Printf("convert: %s could not be put back on the fleet's mod set: %v", node.ID, err)
	}

	name := converterMod + "_" + converterVersion + ".zip"
	if err := registry.Delete(node, "/files/mods/"+name, nodes.WriteTimeout); err != nil {
		log.Printf("convert: %s still holds %s: %v", node.ID, name, err)
	}
}

// waitForLoaded waits until a server is up and its mod has answered, which is the point at
// which its surfaces can be acted on.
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
func writeConvertedArchive(name string, stripped map[string][]byte, measurements map[string]map[string]any) (string, error) {
	path := filepath.Join(fleetSavesDir(), name+"_converted.zip")

	file, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	archive := zip.NewWriter(file)

	for id, raw := range stripped {
		header := &zip.FileHeader{Name: id + ".zip", Method: zip.Deflate, Modified: time.Now()}
		entry, err := archive.CreateHeader(header)
		if err != nil {
			archive.Close()
			return "", err
		}
		if _, err := entry.Write(raw); err != nil {
			archive.Close()
			return "", err
		}
	}

	// The same facts a taken save carries: which servers, which mods, which builds. The
	// bodies come with the world being loaded, not with a conversion.
	facts := fleetFacts{
		CreatedAt: time.Now().UTC(),
		Topology:  registry.List(),
		Bodies:    map[string]string{},
		Mods:      loadModSet().Mods,
		Versions:  map[string]string{},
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

// callMod asks the mod something and waits for an answer that is not empty.
//
// A reply of nothing is not a refusal: while the game is loading a large world it answers
// later than the RCON timeout, and an empty string is what arrives instead. Retried, because
// the alternative is a conversion that reports success and changes nothing.
func callMod(node nodes.Node, fn string, args ...any) error {
	for attempt := 1; attempt <= 5; attempt++ {
		raw, err := modCallRaw(node, fn, args...)
		if err == nil && strings.TrimSpace(raw) != "" {
			return nil
		}
		log.Printf("convert: %s %s attempt %d answered %q (%v)", node.ID, fn, attempt, truncate(raw, 60), err)
		time.Sleep(10 * time.Second)
	}

	return fmt.Errorf("%s never answered %s", node.ID, fn)
}

// modCallRaw runs one mod call and returns the envelope's output as it came.
func modCallRaw(node nodes.Node, fn string, args ...any) (string, error) {
	var envelope struct {
		Output string `json:"output"`
	}

	err := registry.Post(node, "/call", map[string]any{
		"fn": fn, "args": args,
	}, &envelope, nodes.LifecycleTimeout)
	if err != nil {
		return "", err
	}

	return envelope.Output, nil
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "..."
}

// ensureRunning makes sure a server's game is up, and waits for it.
//
// A conversion needs the game running before it strips -- the work advances on ticks -- and
// it must not depend on inheriting a running fleet: an aborted run or a deploy leaves
// servers stopped, and their turn then fails with "not running".
func ensureRunning(node nodes.Node) error {
	for attempt := 1; attempt <= 3; attempt++ {
		if health, err := registry.Health(node); err == nil && health.Running && health.Identified {
			return nil
		}

		// Refused when one is already running, which is a state this is happy to find.
		if err := registry.Post(node, "/start", map[string]string{}, nil, nodes.LifecycleTimeout); err != nil {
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
