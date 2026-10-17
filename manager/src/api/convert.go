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

	result, err := convertSave(name, save)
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
	// Stopped first: a server that is running holds its own world, and it cannot be
	// started on another one while it does.
	if health, err := registry.Health(node); err == nil && health.Running {
		if err := registry.Post(node, "/stop", map[string]string{}, nil, nodes.LifecycleTimeout); err != nil {
			return nil, nil, nil, fmt.Errorf("could not stop the running server: %w", err)
		}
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

	if err := registry.Post(node, "/pause", map[string]bool{"paused": true}, nil, nodes.WriteTimeout); err != nil {
		log.Printf("convert: %s did not pause, carrying on: %v", node.ID, err)
	}

	keep := map[string]any{"platforms": node.Kind == "space", "surfaces": []string{}}
	if node.Kind != "space" {
		// A planet server keeps its own planet and nothing else.
		keep["surfaces"] = []string{node.ID}
	}

	// The mod answers with JSON inside the node's own reply, so it is a string to decode
	// twice: once out of the envelope, once as what the mod said.
	var envelope struct {
		Output string `json:"output"`
	}
	// Answered nothing the first time, on a world this size: the game is still busy and the
	// RCON reply it has not sent yet arrives as an empty string. That is a retry, not a
	// refusal, and it is exactly the difference that made a conversion look finished and
	// produce nothing.
	// The name is not `raw`: this function reads the world's bytes into a variable of that
	// name further down, and one of the two would silently eat the other.
	var stripReply string
	var stripErr error
	for attempt := 1; attempt <= 5; attempt++ {
		stripReply, stripErr = modCallRaw(node, "strip_surfaces", keep)
		if stripErr == nil && strings.TrimSpace(stripReply) != "" {
			break
		}
		log.Printf("convert: %s strip_surfaces attempt %d answered %q (%v)",
			node.ID, attempt, truncate(stripReply, 60), stripErr)
		time.Sleep(10 * time.Second)
	}
	if stripErr != nil {
		return nil, nil, nil, fmt.Errorf("could not strip the surfaces: %w", stripErr)
	}
	if strings.TrimSpace(stripReply) == "" {
		return nil, nil, nil, fmt.Errorf("the strip was never answered: five attempts, nothing said")
	}
	if err := json.Unmarshal([]byte(stripReply), &envelope); err != nil {
		return nil, nil, nil, fmt.Errorf("the strip answered %q, which is not readable: %w",
			truncate(stripReply, 60), err)
	}

	var stripped struct {
		Removed  string         `json:"removed"`
		Emptied  map[string]int `json:"emptied"`
		Surfaces []string       `json:"surfaces"`
	}
	if err := json.Unmarshal([]byte(envelope.Output), &stripped); err != nil {
		log.Printf("convert: %s answered %q, which is not readable: %v", node.ID, truncate(envelope.Output, 60), err)
	}

	if err := registry.Post(node, "/save", map[string]string{}, nil, nodes.WriteTimeout); err != nil {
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

	return raw, stripped.Surfaces, stripped.Emptied, nil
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
