package api

import (
	"archive/zip"
	"log"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// ApplySaveSettingsHandler puts the fleet back to what an archive says it was.
//
// An archive is a world and the structure it lived in: the instances, their custom surfaces,
// the build, and the files the fleet shares. Loading one with a different structure silently
// drops what has nowhere to go, so this is the explicit other half: restore the structure
// first, then load the world into it.
func ApplySaveSettingsHandler(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(filepath.Base(muxVar(r, "save")), ".zip")
	path := filepath.Join(fleetSavesDir(), name+".zip")

	archive, err := zip.OpenReader(path)
	if err != nil {
		fail(w, http.StatusNotFound, "no save called %q: %s", name, err)
		return
	}
	defer archive.Close()

	facts := readFleetFacts(archive.File)
	if facts == nil {
		fail(w, http.StatusBadRequest, "%s carries no fleet.json, so it has no settings to use", name)
		return
	}

	applied := []string{}

	// The world's own speeds and mod set. The archive carries the list, not the archives,
	// so the manager's own copy is what a node is given.
	if len(facts.Speeds) > 0 {
		if err := adoptStoredSpeeds(facts.Speeds); err != nil {
			log.Printf("save settings: the speeds were not taken: %v", err)
		} else {
			applied = append(applied, "per-world speeds")
		}
	}

	if len(facts.Mods) > 0 {
		if err := saveModSet(ModSet{Mods: facts.Mods}); err != nil {
			log.Printf("save settings: the mod set was not stored: %v", err)
		} else {
			pushFleetMods()
			applied = append(applied, "mod set")
		}
	}

	if len(facts.ServerSettings) > 0 || len(facts.GameSettings) > 0 {
		if len(facts.ServerSettings) > 0 {
			canonical.Server = append([]byte(nil), facts.ServerSettings...)
		}
		if len(facts.GameSettings) > 0 {
			canonical.Game = append([]byte(nil), facts.GameSettings...)
		}
		storeCanonical()
		normaliseSettings()
		applied = append(applied, "server and game settings")
	}

	versionResults := map[string]string{}
	if facts.FactorioVersion != "" && facts.FactorioVersion != currentFleetVersion() {
		if _, versionResults, err = adoptFleetVersion(facts.FactorioVersion); err != nil {
			fail(w, http.StatusBadGateway, "could not move the fleet to Factorio %s: %s", facts.FactorioVersion, err)
			return
		}
		applied = append(applied, "Factorio "+facts.FactorioVersion)
	}

	servers := map[string]string{}
	changed := false

	for _, saved := range facts.Topology {
		if saved.ID == "" {
			continue
		}

		if saved.Kind == "custom" && saved.External {
			registry.Add(nodes.Node{
				ID: saved.ID, Name: saved.Name, Kind: "custom", External: true,
				Address: saved.Address, Version: saved.Version,
			})
			servers[saved.ID] = "external entry restored"
			changed = true
			continue
		}

		if saved.Kind == "custom" {
			node, found := registry.Get(saved.ID)
			if !found {
				// The master may still know it even when the manager's entry is gone.
				reconcileWithMaster()
				node, found = registry.Get(saved.ID)
			}
			if found && node.External {
				node.External = false
				registry.Add(node)
				reconcileWithMaster()
				node, found = registry.Get(saved.ID)
			}
			if !found {
				fresh, err := provisionInstanceAs(saved.ID, saved.Name)
				if err != nil {
					servers[saved.ID] = err.Error()
					continue
				}
				node = fresh
			}
			if node.API == "" {
				servers[saved.ID] = "there is no hosted instance to restore it to"
				continue
			}

			node.Name = saved.Name
			node.Kind = "custom"
			node.External = false
			node.Research = saved.Research
			node.Editor = saved.Editor
			node.Version = saved.Version
			if node.Version == "" {
				node.Version = facts.FactorioVersion
			}
			node.Surfaces = saved.Surfaces

			registry.Add(node)
			servers[saved.ID] = "restored"
			changed = true
			continue
		}

		// The core fleet is already here: take the research/editor settings and the build,
		// but never its address -- that belongs to this deployment, not to the archive.
		node, found := registry.Get(saved.ID)
		if !found {
			continue
		}
		node.Research = saved.Research
		node.Editor = saved.Editor
		if saved.Version != "" {
			node.Version = saved.Version
		}
		registry.Add(node)
		servers[saved.ID] = "settings restored"
		changed = true
	}

	if changed {
		saveInstances()
		pushTopologySoon()
	}

	log.Printf("save settings: %s restored %d structure(s)", name, len(servers))
	WriteResponse(w, map[string]any{
		"save":    name,
		"applied": applied,
		"servers": servers,
		"version": versionResults,
	})
}
