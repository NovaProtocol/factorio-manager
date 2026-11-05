package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/OpenFactorioServerManager/factorio-server-manager/factorio"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// The fleet's Factorio version.
//
// One world moves with one client and one build. The version therefore belongs to the fleet
// rather than to a deployment variable: the manager keeps it in its own state, downloads the
// build it needs for conversions, audits and settings dumps, and tells every hosted server to
// install the same one. A node starts the server on the version the manager sends, so the
// fleet cannot drift apart just because nobody redeployed.

const (
	factorioVersionFile = "factorio-version.json"

	// The build baked into the image, used only until a version has been chosen. It is a
	// fallback, not the fleet's version.
	bundledFactorioDir = "/opt/fsm/factorio"
)

type fleetVersionState struct {
	Version string `json:"version"`
}

func currentFleetVersion() string {
	raw, err := os.ReadFile(statePath(factorioVersionFile))
	if err != nil {
		return ""
	}

	var state fleetVersionState
	if err := json.Unmarshal(raw, &state); err != nil {
		log.Printf("version: unreadable, ignoring: %v", err)
		return ""
	}
	return strings.TrimSpace(state.Version)
}

func storeFleetVersion(version string) error {
	encoded, err := json.MarshalIndent(fleetVersionState{Version: version}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(statePath(factorioVersionFile), encoded, 0o644)
}

// managerFactorioDir is the manager's own game for conversion, auditing and the settings
// reference. A selected version is downloaded on demand into the manager's state; without one
// the bundled build is used.
func managerFactorioDir() (string, error) {
	version := currentFleetVersion()
	if version == "" {
		if !factorio.Installed(bundledFactorioDir) {
			return "", fmt.Errorf("no Factorio version is selected and the image has no bundled build")
		}
		return bundledFactorioDir, nil
	}

	return factorio.EnsureInstall(version, filepath.Join(statePath("factorio")), func(format string, args ...any) {
		log.Printf("version: "+format, args...)
	})
}

// FleetVersionHandler reads the fleet's version or sets a new one.
//
// Setting it installs the build in the manager and asks every hosted server to install it too.
// A server that is not reachable is remembered and gets it on its next start, which is also
// what happens to one that is down while the fleet moves.
func FleetVersionHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		version := currentFleetVersion()
		installed := version != "" && factorio.Installed(filepath.Join(statePath("factorio"), version))

		WriteResponse(w, map[string]any{
			"version":       version,
			"installed":     installed,
			"using_bundled": version == "",
			"bundled":       factorio.Installed(bundledFactorioDir),
		})

	case http.MethodPost:
		var body struct {
			Version string `json:"version"`
		}
		if err := decodeBody(r, &body); err != nil {
			fail(w, http.StatusBadRequest, "%s", err)
			return
		}

		// A version change restarts running servers. Save first, so the move does not throw
		// away the ticks since the last save.
		if firstRunningHosted() != "" {
			if _, err := saveWorld("before-version"); err != nil {
				fail(w, http.StatusConflict, "the world could not be saved before the version change: %s", err)
				return
			}
		}

		dir, results, err := adoptFleetVersion(strings.TrimSpace(body.Version))
		if err != nil {
			fail(w, http.StatusBadGateway, "%s", err)
			return
		}

		WriteResponse(w, map[string]any{
			"version": currentFleetVersion(),
			"manager": dir,
			"servers": results,
		})

	default:
		fail(w, http.StatusMethodNotAllowed, "GET or POST")
	}
}

// adoptFleetVersion installs a build in the manager, records it as the fleet's version, and
// tells every hosted server to install it. It is the whole of "use this version", whether the
// interface asked or a save's settings did.
func adoptFleetVersion(version string) (string, map[string]string, error) {
	if !factorio.ValidVersion(version) {
		return "", nil, fmt.Errorf("%q is not a version (expected something like 2.1.23)", version)
	}

	// A build that is already here needs no release-server check; one that is not has to be
	// a real release before anything is written or told to the fleet.
	installed := factorio.Installed(filepath.Join(statePath("factorio"), version))
	if !installed {
		exists, err := factorio.VersionExists(version)
		if err != nil {
			return "", nil, fmt.Errorf("could not ask the release server about %s: %w", version, err)
		}
		if !exists {
			return "", nil, fmt.Errorf("there is no Factorio release called %s", version)
		}
	}

	dir, err := factorio.EnsureInstall(version, filepath.Join(statePath("factorio")), func(format string, args ...any) {
		log.Printf("version: "+format, args...)
	})
	if err != nil {
		return "", nil, err
	}

	if err := storeFleetVersion(version); err != nil {
		return "", nil, err
	}

	// Every hosted server is kept on the same build. The node fetches it if it has to; a
	// server that is running restarts on the new build, which is the point of the change.
	results := map[string]string{}
	for _, node := range registry.Hosted() {
		node.Version = version
		registry.Add(node)

		if !isReachable(node.ID) {
			results[node.ID] = "not reachable; it will install on its next start"
			continue
		}

		var answer map[string]string
		if err := registry.Post(node, "/version",
			map[string]string{"version": version}, &answer, nodes.LifecycleTimeout); err != nil {
			results[node.ID] = err.Error()
			continue
		}
		results[node.ID] = "installed " + answer["installed"]
	}
	saveInstances()

	log.Printf("version: the fleet is on %s (manager at %s)", version, dir)
	return dir, results, nil
}

// FleetVersionCheckHandler answers whether a typed version exists, for the interface's live
// tick or cross. A version already installed needs no network answer.
func FleetVersionCheckHandler(w http.ResponseWriter, r *http.Request) {
	version := strings.TrimSpace(r.URL.Query().Get("version"))

	response := map[string]any{
		"version":   version,
		"valid":     factorio.ValidVersion(version),
		"exists":    false,
		"installed": false,
	}

	if !factorio.ValidVersion(version) {
		WriteResponse(w, response)
		return
	}

	if factorio.Installed(filepath.Join(statePath("factorio"), version)) {
		response["exists"] = true
		response["installed"] = true
		WriteResponse(w, response)
		return
	}

	exists, err := factorio.VersionExists(version)
	if err != nil {
		fail(w, http.StatusBadGateway, "could not ask the release server: %s", err)
		return
	}

	response["exists"] = exists
	WriteResponse(w, response)
}
