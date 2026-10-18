package api

import (
	"archive/zip"
	"context"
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

	planetIDs := []string{}
	for _, node := range registry.List() {
		if node.ID != "space" && node.ID != "nauvis" {
			planetIDs = append(planetIDs, node.ID)
		}
	}

	// The slow part is nauvis: it cannot be deleted, so it is taken apart entity by entity.
	// Do that once, into a base with nauvis gone, and derive the other planets from it.
	conversion.step("making the nauvisless save")
	base, _, err := convertLocal("nauvisless", save, planetIDs, modArchive, converterZip)
	if err != nil {
		return nil, fmt.Errorf("the nauvisless save failed: %w", err)
	}
	log.Printf("convert: nauvisless base built (%d bytes)", len(base))

	stripped := map[string][]byte{}
	measurements := map[string]map[string]any{}

	for i, node := range registry.List() {
		if conversion.cancelled() {
			return nil, fmt.Errorf("cancelled")
		}

		conversion.at(node.ID, "", "converting", i+1, 0, 0)

		source, keep := save, []string{node.ID}
		if node.ID == "space" {
			source, keep = base, []string{}
		} else if node.ID != "nauvis" {
			source = base
		}

		out, measured, err := convertLocal(node.ID, source, keep, modArchive, converterZip)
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

	path, err := writeConvertedArchive(name, stripped, measurements)
	if err != nil {
		return nil, err
	}

	log.Printf("convert: wrote %s", path)
	return result, nil
}

// convertLocal runs one conversion in the manager's own instance. bg is nil: the runner
// holds the sequence and reports through the job's step log.
func convertLocal(name string, save []byte, keep []string, modArchive, converterZip []byte) ([]byte, map[string]any, error) {
	conversion.step("starting the manager's own Factorio for %s", name)

	result, err := converter.Run(context.Background(), converter.Config{
		FactorioDir:  "/opt/fsm/factorio",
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

// fleetModArchive reads every mod the fleet runs from a node. It is a file read: the node's
// game is down, and the conversion never asks it to do anything.
func fleetModArchive() ([]byte, error) {
	for _, node := range registry.List() {
		response, err := registry.Stream(node, "/mods/archive", nodes.ReadTimeout)
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err == nil && len(raw) > 0 {
			return raw, nil
		}
	}
	return nil, fmt.Errorf("no node could hand over the mod set")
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
