package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/factorio"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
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

// dumpSettingsReference runs the manager's own game in a workspace of its own -- a copy of the
// fleet's mods, not the live directory -- and stores what it reports.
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

// runSettingsReference takes the reference and hands the mod-settings.dat it wrote to the
// servers that can take it. Both halves are the manager's own: the run reads its own mods in
// its own workspace, and the handout only ever goes to a node the board says is there.
func runSettingsReference(handout []nodes.Node) (map[string]any, error) {
	reference, err := dumpSettingsReference()
	if err != nil {
		return nil, err
	}

	pregenerated := 0
	for _, node := range handout {
		if handSettingsFileTo(node) {
			pregenerated++
		}
	}

	// Mods is the staleness key, which also carries the installed file names. Count the mod
	// names where the set has them, and fall back to the archives when it does not: a set
	// with no mod-list.json still runs the mods it holds, and reporting zero would be a lie.
	enabled, files := 0, 0
	for _, entry := range reference.Mods {
		if strings.HasPrefix(entry, "file:") {
			files++
		} else {
			enabled++
		}
	}
	if enabled == 0 {
		enabled = files
	}

	log.Printf("settings reference: %d settings from %d enabled mods", len(reference.Settings), enabled)

	return map[string]any{
		"settings":     len(reference.Settings),
		"mods":         enabled,
		"takenAt":      reference.TakenAt.Format(time.RFC3339),
		"pregenerated": pregenerated,
	}, nil
}

// hostedForHandout is the servers that can be handed the file: the board says they are there
// and their game is not running. A node that is gone is skipped without being contacted.
func hostedForHandout() []nodes.Node {
	out := []nodes.Node{}
	for _, node := range registry.Hosted() {
		if isReachable(node.ID) && !isRunning(node.ID) {
			out = append(out, node)
		}
	}
	return out
}

// FleetSettingsReferenceHandler is the reference as the fleet sees it: read it, or take a new
// one. It is a fleet route rather than a node's because the answer belongs to the fleet's mod
// set -- which is the manager's -- and because generating one must work with no node at all.
func FleetSettingsReferenceHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		WriteResponse(w, settingsReferenceResponse())

	case http.MethodPost:
		response, err := runSettingsReference(hostedForHandout())
		if err != nil {
			fail(w, http.StatusBadGateway, "%s", err)
			return
		}
		WriteResponse(w, response)

	default:
		fail(w, http.StatusMethodNotAllowed, "GET or POST")
	}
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
