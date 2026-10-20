package api

import (
	"encoding/json"
	"fmt"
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

// withoutUnsafeSettings forces the settings the manager owns, wherever a server-settings.json
// comes from.
//
//   - The game's own autosave is off: the manager saves the world on its own timer, and six
//     game timers are six different moments of one world (see savecycle.go).
//   - Auto-pause is off: pausing is the manager's decision, not the game's.
//   - Only admins may pause: a non-admin must not be able to stop the world from the console.
//
// Name and description are left alone. They are the manager's, not the settings page's, so the
// page does not offer them; changing them here would overwrite whatever the manager wrote.
func withoutUnsafeSettings(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}

	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		log.Printf("settings: could not read the server settings to apply the fleet's rules: %v", err)
		return raw
	}

	forced := []struct {
		key   string
		value any
	}{
		{"autosave_interval", float64(0)},
		{"auto_pause", false},
		{"auto_pause_when_players_connect", false},
		{"only_admins_can_pause_the_game", true},
	}

	changed := false
	for _, rule := range forced {
		if settings[rule.key] != rule.value {
			settings[rule.key] = rule.value
			changed = true
		}
	}
	if !changed {
		return raw
	}

	encoded, err := json.Marshal(settings)
	if err != nil {
		log.Printf("settings: could not write the server settings back: %v", err)
		return raw
	}

	return encoded
}

// withSettingsDefaults fills in keys a server's file does not have yet, from the manager's
// own copy of Factorio's example. That is what makes `admins`, the networking limits and the
// map-streaming limits appear on a fleet whose settings file predates them; the server's own
// values always win.
func withSettingsDefaults(raw []byte) []byte {
	example := filepath.Join(managerFactorioDir, "data", "server-settings.example.json")
	encoded, err := os.ReadFile(example)
	if err != nil {
		return raw
	}

	var defaults map[string]any
	if err := json.Unmarshal(encoded, &defaults); err != nil {
		return raw
	}

	var current map[string]any
	if err := json.Unmarshal(raw, &current); err != nil {
		return raw
	}

	// The example file leaves admins out when it is empty, but the fleet's copy needs the
	// field so the page can show it and the save can carry it to every server.
	if _, present := defaults["admins"]; !present {
		defaults["admins"] = []any{}
	}

	for key, value := range current {
		defaults[key] = value
	}

	merged, err := json.Marshal(defaults)
	if err != nil {
		return raw
	}
	return merged
}

// settingsForNode is the fleet's copy with this instance's name. Name and description are
// the manager's, not the page's: every node must announce itself as the instance it is, even
// though the page shows one shared settings file.
func settingsForNode(raw []byte, node nodes.Node) []byte {
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		return raw
	}
	settings["name"] = node.Name

	encoded, err := json.Marshal(settings)
	if err != nil {
		return raw
	}
	return encoded
}

// fleetSettingsBytes reads server-settings.json for the settings page.
//
// It is a file on every node, not something the game computes: a stopped fleet still has one,
// and the page must not depend on starting a server to show it. A running server is preferred
// because its file is the one in use; any reachable stopped server is a valid fallback.
func fleetSettingsBytes() ([]byte, bool) {
	for _, runningOnly := range []bool{true, false} {
		for _, node := range registry.Hosted() {
			if runningOnly && !isRunning(node.ID) {
				continue
			}
			if !isReachable(node.ID) {
				continue
			}
			raw, err := readAll(node, "/settings")
			if err != nil {
				continue
			}
			return withoutUnsafeSettings(withSettingsDefaults(raw)), true
		}
	}
	return nil, false
}

// fleetGameSettingsBytes is the same for mod-settings.dat. It is binary, so it is not sanitized.
func fleetGameSettingsBytes() ([]byte, bool) {
	for _, runningOnly := range []bool{true, false} {
		for _, node := range registry.Hosted() {
			if runningOnly && !isRunning(node.ID) {
				continue
			}
			if !isReachable(node.ID) {
				continue
			}
			raw, err := readAll(node, "/game-settings")
			if err != nil {
				continue
			}
			return raw, true
		}
	}
	return nil, false
}

// fleetSettingsDefaultsBytes asks a running server first, then a reachable stopped one. The
// defaults are shipped with the Factorio build; a node without the build answers 404 and the
// next one is tried.
func fleetSettingsDefaultsBytes() ([]byte, bool) {
	for _, runningOnly := range []bool{true, false} {
		for _, node := range registry.Hosted() {
			if runningOnly && !isRunning(node.ID) {
				continue
			}
			if !isReachable(node.ID) {
				continue
			}
			raw, err := readAll(node, "/settings/defaults")
			if err != nil {
				continue
			}
			return raw, true
		}
	}
	return nil, false
}

// normaliseSettings puts the fleet's copy of both settings files on every server.
func normaliseSettings() {
	fleet := registry.Hosted()

	// Nothing held yet, so take the first server that answers as the fleet's copy. A
	// running server is preferred, but the files are static: a reachable stopped server
	// has the same settings and must not require the world to be up.
	if len(canonical.Server) == 0 || len(canonical.Game) == 0 {
		found := false
		for _, runningOnly := range []bool{true, false} {
			for _, node := range fleet {
				if runningOnly && !isRunning(node.ID) {
					continue
				}
				if !isReachable(node.ID) {
					continue
				}
				if err := readCanonical(node); err != nil {
					log.Printf("settings: could not read them from %s: %v", node.ID, err)
					continue
				}
				log.Printf("settings: took the fleet's copy from %s", node.ID)
				found = true
				break
			}
			if found {
				break
			}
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
			if err := put(node, "/settings", settingsForNode(withoutUnsafeSettings(canonical.Server), node)); err != nil {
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

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("node answered %s", response.Status)
	}

	return io.ReadAll(io.LimitReader(response.Body, 4<<20))
}

func put(node nodes.Node, path string, body []byte) error {
	return registry.Put(node, path, strings.NewReader(string(body)), nil, nodes.WriteTimeout)
}

// FleetSettingsDefaultsHandler serves the defaults the settings page offers, taken from
// whichever server is running rather than from a file in the manager's image.
func FleetSettingsDefaultsHandler(w http.ResponseWriter, r *http.Request) {
	if raw, ok := fleetSettingsDefaultsBytes(); ok {
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		_, _ = w.Write(raw)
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
