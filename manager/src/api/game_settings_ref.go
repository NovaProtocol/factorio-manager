package api

import (
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/OpenFactorioServerManager/factorio-server-manager/factorio"
)

// The settings reference the fleet checks its values against.
//
// One file for the whole fleet, because the fleet runs one mod set and the manager is what holds
// that set. It is stored rather than taken on demand: the editor wants it on every page view, and
// running a game per page view would be both slow and impossible while the mods are changing.
const settingsReferenceFile = "mod-settings-reference.json"

// The manager's own Factorio, the one it converts with. The reference comes out of the same
// install, so it is the same game the fleet runs.
const managerFactorioDir = "/opt/fsm/factorio"

func settingsReferencePath() string {
	return statePath(settingsReferenceFile)
}

func loadSettingsReference() *factorio.SettingsReference {
	raw, err := os.ReadFile(settingsReferencePath())
	if err != nil {
		return nil
	}

	var reference factorio.SettingsReference
	if err := json.Unmarshal(raw, &reference); err != nil {
		log.Printf("settings reference: unreadable, ignoring: %v", err)
		return nil
	}
	return &reference
}

func storeSettingsReference(reference *factorio.SettingsReference) error {
	encoded, err := json.MarshalIndent(reference, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(settingsReferencePath(), encoded, 0o644)
}

// settingsReferenceResponse is what the settings page is told: the reference, and whether it
// still describes the mods the fleet has enabled now.
func settingsReferenceResponse() *factorio.SettingsReferenceResponse {
	reference := loadSettingsReference()

	response := &factorio.SettingsReferenceResponse{
		Path:      settingsReferencePath(),
		Present:   reference != nil,
		Reference: reference,
	}
	if reference != nil {
		response.Current = sameModSet(reference.Mods, factorio.EnabledModSet(statePath("mods")))
	}
	return response
}

// dumpSettingsReference runs the manager's own game and stores what it reports.
func dumpSettingsReference() (*factorio.SettingsReference, error) {
	modsDir := statePath("mods")

	// A dump of an empty mods directory would describe the base game and nothing else, which
	// would then lock every setting the fleet actually declares.
	entries, err := os.ReadDir(modsDir)
	if err != nil || len(entries) == 0 {
		return nil, fmt.Errorf("the manager holds no mods at %s to take a reference from", modsDir)
	}

	reference, err := factorio.DumpSettingsReference(managerFactorioDir, modsDir)
	if err != nil {
		return nil, err
	}
	if err := storeSettingsReference(reference); err != nil {
		return nil, err
	}

	log.Printf("settings reference: %d settings from %d entries in the fleet's set",
		len(reference.Settings), len(reference.Mods))

	return reference, nil
}

// sameModSet compares a reference's mod set with the mods enabled now, in order, because the
// list is built sorted on both sides.
func sameModSet(taken, current []string) bool {
	if len(taken) != len(current) {
		return false
	}
	for i := range taken {
		if taken[i] != current[i] {
			return false
		}
	}
	return true
}
