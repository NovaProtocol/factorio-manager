package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/bootstrap"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// The active profile is the manager's single unit of world state. Every progress path is
// derived from it; fleet identity (users, topology, addresses, the Factorio cache) stays in
// the state directory.
var (
	profileMu      sync.RWMutex
	currentProfile profile.Paths
)

func setCurrentProfile(paths profile.Paths) {
	profileMu.Lock()
	currentProfile = paths
	profileMu.Unlock()
}

func activeProfile() profile.Paths {
	profileMu.RLock()
	paths := currentProfile
	profileMu.RUnlock()
	return paths
}

// hasActiveProfile is the guard for every route that needs a world. A manager with no profile
// is a valid state: the profile index is the way back, and start is disabled.
func hasActiveProfile() bool {
	return activeProfile().Dir != ""
}

func profilePath(name string) string { return filepath.Join(activeProfile().Dir, name) }
func profileMetaPath(name string) string {
	return filepath.Join(activeProfile().MetaDir, name)
}
func profileModsDir() string     { return activeProfile().ModsDir }
func profileSavesDir() string    { return activeProfile().SavesDir }
func profileAutosaveDir() string { return activeProfile().AutosaveDir }

// EnsureProfile creates or adopts a profile before the manager serves anything. It also
// seeds the connector, because a fleet without it routes nobody.
func EnsureProfile() error {
	profile.SetRoot(bootstrap.GetConfig().ProfileRoot)

	paths, err := profile.Active()
	if err != nil {
		// Do not invent a default profile: a fresh manager with no profiles must show the
		// "no profile selected" state, and the profile index is where one is created.
		list, listErr := profile.List()
		if listErr == nil && len(list) > 0 {
			if activateErr := profile.Activate(list[0].Name); activateErr != nil {
				return activateErr
			}
			paths, err = profile.Active()
		}
		if err != nil {
			setCurrentProfile(profile.Paths{})
			canonical.Server = nil
			canonical.Game = nil
			log.Printf("profile: none selected")
			return nil
		}
	}
	setCurrentProfile(paths)
	loadExpected()

	LoadCanonical()
	ensureModSet()
	log.Printf("profile: %s at %s", paths.Name, paths.Dir)
	return nil
}

// profileDefaults is what a new profile starts with: Factorio's own example settings, the
// fleet's seed, and a connector archive if the manager already holds one. The connector is
// fetched again into the active profile by refreshConnector, so a missing archive here is
// not fatal.
func profileDefaultsOfKind(kind string) profile.Defaults {
	defaults := profileDefaults()
	defaults.Type = kind
	if kind == profile.TypeSingle {
		// A solo world still carries the connector for telemetry and speed control, but its
		// mod runs in single mode: no topology, no planet connectors or server selector.
		// Its pause/autosave settings stay as the owner set them.
	} else {
		defaults.ServerSettings = applyFleetServerSettings(defaults.ServerSettings)
	}
	return defaults
}

func profileDefaults() profile.Defaults {
	defaults := profile.Defaults{
		Config: []byte("[general]\nlocale=en\n"),
	}

	if raw, err := os.ReadFile(filepath.Join(bundledFactorioDir, "data", "server-settings.example.json")); err == nil {
		defaults.ServerSettings = raw
	}

	if raw, err := os.ReadFile(filepath.Join(bundledFactorioDir, "data", "map-gen-settings.example.json")); err == nil {
		var settings map[string]any
		if json.Unmarshal(raw, &settings) == nil {
			if seed, err := strconv.ParseUint(os.Getenv("MAP_SEED"), 10, 32); err == nil {
				settings["seed"] = seed
			}
			if encoded, err := json.MarshalIndent(settings, "", "  "); err == nil {
				defaults.MapGen = encoded
			}
		}
	}

	archive := filepath.Join(statePath("mods"), fmt.Sprintf("%s_%s.zip", connectorMod, connectorVersion))
	if raw, err := os.ReadFile(archive); err == nil {
		defaults.ConnectorName = connectorMod
		defaults.ConnectorVersion = connectorVersion
		defaults.ConnectorZip = raw
	}

	return defaults
}

// resetForProfile drops the runtime caches that describe a world. Platform copies, bodies,
// expected states and pushed signatures all belong to the profile that was active.
func resetForProfile() {
	setMu.Lock()
	modSeen = map[string]string{}
	setMu.Unlock()

	topologyMu.Lock()
	topologySeen = map[string]string{}
	wasUp = map[string]bool{}
	topologyBusy = map[string]bool{}
	topologyMu.Unlock()

	boardMu.Lock()
	board = map[string]ServerState{}
	boardMu.Unlock()

	expectedMu.Lock()
	expected = map[string]string{}
	expectedMu.Unlock()

	bodyMu.Lock()
	body = map[string]string{}
	bodyMu.Unlock()
	bodiesOnce = sync.Once{}

	statusMu.Lock()
	heartbeats = map[string]*serverHeartbeat{}
	statusSig = map[string]string{}
	statusAt = map[string]time.Time{}
	statusInFlight = map[string]bool{}
	statusMu.Unlock()

	resetResearch()
	researchForget()
	resetPlatformState()
	ledgerReset()

	// The new profile may legitimately have no settings file; without clearing the
	// in-memory copy first, the previous profile's settings would be served as its own.
	canonical.Server = nil
	canonical.Game = nil
	loadExpected()
	LoadCanonical()
}

// ProfilesHandler lists every profile and marks the active one.
func ProfilesHandler(w http.ResponseWriter, r *http.Request) {
	list, err := profile.List()
	if err != nil {
		fail(w, http.StatusInternalServerError, "%s", err)
		return
	}
	WriteResponse(w, list)
}

// ActiveProfileHandler is the active profile and its on-disk facts.
func ActiveProfileHandler(w http.ResponseWriter, r *http.Request) {
	paths, err := profile.Active()
	if err != nil {
		WriteResponse(w, nil)
		return
	}
	meta, _ := profile.LoadMeta(paths)

	WriteResponse(w, map[string]any{
		"name":             paths.Name,
		"dir":              paths.Dir,
		"type":             meta.Kind(),
		"created_at":       meta.CreatedAt,
		"factorio_version": meta.FactorioVersion,
		"live_saves":       countZips(paths.SavesDir),
		"autosaves":        countZips(paths.AutosaveDir),
		"mods":             countZips(paths.ModsDir),
	})
}

// CreateProfileHandler creates a profile with defaults; it does not activate it. A
// Single Server profile may be created without a save: the node's normal start path
// runs Factorio with --create the first time the profile is started.
func CreateProfileHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}

	if !profile.ValidName(body.Name) {
		fail(w, http.StatusBadRequest, "a profile name is lowercase letters, digits, hyphens and underscores, up to 63 characters")
		return
	}

	kind := profile.TypeMulti
	if body.Type == profile.TypeSingle {
		kind = profile.TypeSingle
	}
	paths, err := profile.Create(body.Name, profileDefaultsOfKind(kind))
	if err != nil {
		fail(w, http.StatusConflict, "%s", err)
		return
	}
	WriteResponse(w, map[string]string{"name": paths.Name, "dir": paths.Dir, "type": kind})
}

// ActivateProfileHandler saves and stops the fleet, then switches the pointer. A failed
// save aborts the switch, because it would lose the world being left behind.
func ActivateProfileHandler(w http.ResponseWriter, r *http.Request) {
	name := muxVar(r, "profile")

	if firstRunningHosted() != "" {
		if _, err := saveWorld("before-switch"); err != nil {
			fail(w, http.StatusConflict, "the current world could not be saved, so it was not switched: %s", err)
			return
		}
		fleetAction("/kill", map[string]string{}, nodes.WriteTimeout, true)
	}

	if err := profile.Activate(name); err != nil {
		fail(w, http.StatusNotFound, "%s", err)
		return
	}

	paths, err := profile.Active()
	if err != nil {
		fail(w, http.StatusInternalServerError, "%s", err)
		return
	}
	setCurrentProfile(paths)
	resetForProfile()
	ensureModSet()
	LoadCanonical()

	log.Printf("profile: switched to %s", paths.Name)
	WriteResponse(w, map[string]string{"active": paths.Name, "dir": paths.Dir})
}

func countZips(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".zip" {
			count++
		}
	}
	return count
}
