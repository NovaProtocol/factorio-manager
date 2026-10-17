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
	Name     string                    `json:"name"`
	Servers  map[string]string         `json:"servers"`
	Surfaces map[string][]string       `json:"surfaces,omitempty"`
	Emptied  map[string]map[string]int `json:"emptied,omitempty"`
}

// ConvertSaveHandler takes an uploaded save and writes the fleet's version of it.
func ConvertSaveHandler(w http.ResponseWriter, r *http.Request) {
	fleetOperation()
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

	for _, node := range registry.List() {
		if !isReachable(node.ID) {
			result.Servers[node.ID] = "unreachable"
			continue
		}

		out, surfaces, emptied, err := convertOnOne(node, name, save)
		if err != nil {
			log.Printf("convert: %s: %v", node.ID, err)
			result.Servers[node.ID] = err.Error()
			continue
		}

		stripped[node.ID] = out
		result.Servers[node.ID] = "ok"
		result.Surfaces[node.ID] = surfaces
		result.Emptied[node.ID] = emptied
		log.Printf("convert: %s now holds %v", node.ID, surfaces)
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

	path, err := writeConvertedArchive(name, stripped)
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
func convertOnOne(node nodes.Node, name string, save []byte) ([]byte, []string, map[string]int, error) {
	// The game is put in a known state before anything is placed on it: stopped if it is
	// running, because a server holds its own world in memory and cannot be started on
	// another one while it does -- and started if it is not, because the strip is a job that
	// advances on ticks and needs a game that is running.
	//
	// It used to depend on whatever state it inherited. An aborted run or a deploy leaves
	// servers stopped, and four of six then failed with "not running" and "connection
	// refused" when their turn came.
	if health, err := registry.Health(node); err == nil && health.Running {
		if err := registry.Post(node, "/stop", map[string]string{}, nil, nodes.LifecycleTimeout); err != nil {
			log.Printf("convert: %s would not stop cleanly, stopping it outright: %v", node.ID, err)
			if err := registry.Post(node, "/kill", map[string]string{}, nil, nodes.WriteTimeout); err != nil {
				log.Printf("convert: %s would not stop: %v", node.ID, err)
			}
		}
	}

	if err := ensureRunning(node); err != nil {
		return nil, nil, nil, err
	}

	// Under a name of its own, never the one it arrived with: an upload called
	// "nauvis.zip" would otherwise land on top of the nauvis server's own world.
	fileName := name + "-converting.zip"
	defer func() {
		if err := registry.Delete(node, "/saves/"+fileName, nodes.WriteTimeout); err != nil {
			log.Printf("convert: could not remove %s from %s afterwards: %v", fileName, node.ID, err)
		}
	}()

	if err := registry.Put(node, "/saves/"+fileName, strings.NewReader(string(save)), nil, nodes.WriteTimeout); err != nil {
		return nil, nil, nil, fmt.Errorf("could not place the save: %w", err)
	}

	if err := registry.Post(node, "/start", map[string]string{"save": fileName}, nil, nodes.LifecycleTimeout); err != nil {
		return nil, nil, nil, fmt.Errorf("could not start on the save: %w", err)
	}

	// A save this fleet is asked to convert can be a hundred megabytes or more, and the
	// game has to load all of it before its surfaces can be touched: three minutes was a
	// guess about the size of the world, and a real one did not fit in it.
	if !waitForLoaded(node, 30*time.Minute) {
		return nil, nil, nil, fmt.Errorf("the server never came up on the save")
	}

	// Every planet this fleet knows about, before anything is taken away. A save may have
	// been made before a planet existed -- or by a player who never went there -- and a
	// server without its own surface is the thing this whole conversion exists to avoid.
	if err := callMod(node, "create_surfaces"); err != nil {
		log.Printf("convert: %s could not create the surfaces, carrying on: %v", node.ID, err)
	}

	// Deliberately not paused while the strip runs. Tick handlers do not fire while the game
	// is paused, and the strip advances a batch per tick -- so pausing first, as this used
	// to, made the job begin and then never take a single step: "stripping 4 surface(s)" and
	// then eight minutes of nothing, with no error to explain it. Commands work while
	// paused, which is why this looked safe; ticks do not.
	//
	// The game runs while its world is being cut down, and is stopped afterwards as usual:
	// save, then stop.

	keep := map[string]any{"platforms": node.Kind == "space", "surfaces": []string{}}
	if node.Kind != "space" {
		// A planet server keeps its own planet and nothing else.
		keep["surfaces"] = []string{node.ID}
	}

	// The strip is a job on the server, not a call: a 170MB world cannot be stripped inside
	// an RCON round trip, which is what made the work vanish while the conversion reported
	// success. Begun here, watched while it runs, and stopped if somebody asks.
	if err := callMod(node, "strip_begin", keep); err != nil {
		return nil, nil, nil, fmt.Errorf("could not begin the strip: %w", err)
	}

	deadline := time.Now().Add(90 * time.Minute)
	for {
		if conversion.cancelled() {
			if _, err := modCallRaw(node, "strip_cancel"); err != nil {
				log.Printf("convert: %s did not stop cleanly: %v", node.ID, err)
			}
			return nil, nil, nil, fmt.Errorf("cancelled")
		}

		raw, err := modCallRaw(node, "strip_status")
		if err == nil && strings.TrimSpace(raw) != "" {
			var status struct {
				Done     bool   `json:"done"`
				Surface  string `json:"surface"`
				Phase    string `json:"phase"`
				Index    int    `json:"index"`
				Total    int    `json:"total"`
				Entities int    `json:"entities"`
				Chunks   int    `json:"chunks"`
			}
			if json.Unmarshal([]byte(raw), &status) == nil {
				conversion.at(node.ID, status.Surface, status.Phase, status.Index, status.Entities, status.Chunks)

				if status.Done {
					log.Printf("convert: %s stripped: %d entities, %d chunks",
						node.ID, status.Entities, status.Chunks)
					break
				}
			}
		}

		if time.Now().After(deadline) {
			return nil, nil, nil, fmt.Errorf("the strip never finished")
		}

		time.Sleep(5 * time.Second)
	}

	var summary struct {
		Entities int    `json:"entities"`
		Chunks   int    `json:"chunks"`
		Removed  string `json:"removed"`
	}
	if raw, err := modCallRaw(node, "strip_finish"); err == nil {
		if err := json.Unmarshal([]byte(raw), &summary); err != nil {
			log.Printf("convert: %s strip summary was %q", node.ID, truncate(raw, 80))
		}
	} else {
		return nil, nil, nil, fmt.Errorf("the strip could not be finished: %w", err)
	}

	log.Printf("convert: %s holds %q after the strip", node.ID, summary.Removed)

	if err := retryPost(node, "/save", map[string]string{}); err != nil {
		return nil, nil, nil, fmt.Errorf("could not save the stripped world: %w", err)
	}

	if err := registry.Post(node, "/stop", map[string]string{}, nil, nodes.LifecycleTimeout); err != nil {
		return nil, nil, nil, fmt.Errorf("could not stop afterwards: %w", err)
	}

	response, err := registry.Stream(node, "/saves/"+fileName, nodes.WriteTimeout)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("could not read the stripped save back: %w", err)
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, nil, nil, err
	}

	var removed []string
	if summary.Removed != "" {
		removed = strings.Split(summary.Removed, ",")
	}

	return raw, removed, nil, nil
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
func writeConvertedArchive(name string, stripped map[string][]byte) (string, error) {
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
