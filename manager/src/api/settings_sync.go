package api

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// One copy of the settings for the whole fleet.
//
// A fleet whose servers disagree about whether to pause when nobody is connected, or about
// which mod settings are in force, is not one world. So the manager keeps a copy of each
// setting and puts it on every server when the fleet starts -- the servers are brought into
// line with it rather than the manager reading one and hoping the rest match.

type canonicalSettings struct {
	Server []byte // server-settings.json, as bytes rather than as a struct: it is handed
	// straight back to the nodes, and every field of it, known or not, is the fleet's.
	Game []byte // mod-settings.dat, the game's own file
}

// canonical is read from whichever server answers first and kept for the fleet to be
// brought into line with. A server being used as the source the first time is deliberate:
// on a fleet that is already in step, any of them is the fleet's settings.
var canonical = &canonicalSettings{}

// withoutGameAutosave turns the game's own autosave off, wherever a server-settings.json comes from.
//
// A dedicated server autosaves on its own timer, and six of those are six different moments of one
// world -- which is exactly what the manager's own save exists to avoid (see savecycle.go). The key
// is forced rather than left to whoever edits the file, because a settings file that turns it back
// on would quietly reintroduce the split the manager is here to prevent.
func withoutGameAutosave(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}

	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		log.Printf("settings: could not read the server settings to switch the game's autosave off: %v", err)
		return raw
	}

	if settings["autosave_interval"] == float64(0) {
		return raw
	}

	settings["autosave_interval"] = 0
	encoded, err := json.Marshal(settings)
	if err != nil {
		log.Printf("settings: could not write the server settings back: %v", err)
		return raw
	}

	log.Print("settings: the game's own autosave is off; the manager saves the world")
	return encoded
}

// normaliseSettings puts the fleet's copy of both settings files on every server.
func normaliseSettings() {
	fleet := registry.Hosted()

	// Nothing held yet, so take the first server that answers as the fleet's copy.
	if len(canonical.Server) == 0 || len(canonical.Game) == 0 {
		for _, node := range fleet {
			if !isRunning(node.ID) {
				continue
			}
			if err := readCanonical(node); err != nil {
				log.Printf("settings: could not read them from %s: %v", node.ID, err)
				continue
			}
			log.Printf("settings: took the fleet's copy from %s", node.ID)
			break
		}
	}

	if len(canonical.Server) == 0 && len(canonical.Game) == 0 {
		log.Print("settings: nothing to compare the fleet against yet")
		return
	}

	for _, node := range fleet {
		if !isReachable(node.ID) {
			continue
		}

		if len(canonical.Server) > 0 {
			if err := put(node, "/settings", withoutGameAutosave(canonical.Server)); err != nil {
				log.Printf("settings: %s refused server-settings.json: %v", node.ID, err)
			}
		}
		if len(canonical.Game) > 0 {
			if err := put(node, "/game-settings", canonical.Game); err != nil {
				log.Printf("settings: %s refused mod-settings.dat: %v", node.ID, err)
			}
		}
	}

	log.Printf("settings: put the fleet's copy on every server")
}

// The fleet's copy, kept on disk as well as in memory.
//
// One copy of the settings for the whole fleet is the point, and a manager that restarts with the
// world down has nobody to read them from: without this the settings pages would come back empty
// until some server was started. Saved on every change, loaded at startup.
const canonicalSettingsFile = "settings-canonical.json"

// LoadCanonical reads the fleet's copy back at startup.
func LoadCanonical() {
	loadCanonical()
}

func loadCanonical() {
	raw, err := os.ReadFile(statePath(canonicalSettingsFile))
	if err != nil {
		return
	}

	var stored canonicalSettings
	if err := json.Unmarshal(raw, &stored); err != nil {
		log.Printf("settings: ignoring an unreadable copy of the fleet's settings: %v", err)
		return
	}

	canonical.Server = stored.Server
	canonical.Game = stored.Game
}

func storeCanonical() {
	encoded, err := json.MarshalIndent(canonical, "", "  ")
	if err != nil {
		log.Printf("settings: could not encode the fleet's copy: %v", err)
		return
	}

	if err := os.WriteFile(statePath(canonicalSettingsFile), encoded, 0o644); err != nil {
		log.Printf("settings: could not keep the fleet's copy: %v", err)
	}
}

// readCanonical takes the fleet's copy from a server that is up, and keeps it.
func readCanonical(node nodes.Node) error {
	server, err := readAll(node, "/settings")
	if err != nil {
		return err
	}

	game, err := readAll(node, "/game-settings")
	if err != nil {
		return err
	}

	canonical.Server = server
	canonical.Game = game
	storeCanonical()
	return nil
}

func readAll(node nodes.Node, path string) ([]byte, error) {
	response, err := registry.Stream(node, path, nodes.ReadTimeout)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	return io.ReadAll(io.LimitReader(response.Body, 4<<20))
}

func put(node nodes.Node, path string, body []byte) error {
	return registry.Put(node, path, strings.NewReader(string(body)), nil, nodes.WriteTimeout)
}

// FleetSettingsDefaultsHandler serves the defaults the settings page offers, taken from
// whichever server is running rather than from a file in the manager's image.
func FleetSettingsDefaultsHandler(w http.ResponseWriter, r *http.Request) {
	for _, node := range registry.Hosted() {
		if !isRunning(node.ID) {
			continue
		}

		response, err := registry.Stream(node, "/settings/defaults", nodes.ReadTimeout)
		if err != nil {
			continue
		}
		defer response.Body.Close()

		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		if _, err := io.Copy(w, response.Body); err != nil {
			log.Printf("settings defaults: streaming from %s failed: %v", node.ID, err)
		}
		return
	}

	// Nobody to ask, so the manager reads its own game: it ships the same example file the servers
	// do, and the page only needs the defaults to mark a field that still holds one. Answering 502
	// here made the settings page fail while the world was down.
	if raw, err := os.ReadFile(filepath.Join(managerFactorioDir, "data", "server-settings.example.json")); err == nil {
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		_, _ = w.Write(raw)
		return
	}

	log.Print("settings defaults: no server is running and the manager's own copy is missing")
	WriteResponse(w, map[string]any{})
}
