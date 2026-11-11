package api

import (
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// The profile debug page is manager-owned. The debug mod is only the generic
// server-side execution channel; it does not know about connector sync or any other
// manager feature.

type debugAction struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type profileDebugState struct {
	Profile   string        `json:"profile"`
	Type      string        `json:"type"`
	DebugMode bool          `json:"debug_mode"`
	Running   bool          `json:"running"`
	Checks    []debugCheck  `json:"checks"`
	Actions   []debugAction `json:"actions"`
}

func ProfileDebugHandler(w http.ResponseWriter, r *http.Request) {
	name := muxVar(r, "profile")
	if _, found := profileByName(name); !found {
		fail(w, http.StatusNotFound, "no profile called %q", name)
		return
	}

	meta, err := profile.LoadMeta(profile.PathsFor(name))
	if err != nil {
		fail(w, http.StatusInternalServerError, "%s", err)
		return
	}

	state := profileDebugState{
		Profile:   name,
		Type:      meta.Kind(),
		DebugMode: debugModeEnabled(),
		Running:   firstRunningHosted() != "",
		Checks:    []debugCheck{},
		Actions:   []debugAction{},
	}
	if state.Type == profile.TypeMulti {
		state.Checks = append(state.Checks, debugCheck{
			ID: "ledger", Name: "Ledger",
			Description: "Check the connector ledger database and the ledger inside every fleet archive, " +
				"or rebuild it from a temporary tick-frozen instance.",
		})
		state.Actions = append(state.Actions, debugAction{
			ID: "connector-sync", Name: "Full connector sync",
			Description: "Reconcile every planet's connector request groups, cargo and layout from the real sources. " +
				"This is manager logic running through the connector; the debug mod provides the operator channel and preflight.",
		})
	}
	WriteResponse(w, state)
}

func ProfileDebugModeHandler(w http.ResponseWriter, r *http.Request) {
	name := muxVar(r, "profile")
	if !hasActiveProfile() || activeProfile().Name != name {
		fail(w, http.StatusConflict, "open %s before changing its debug mode", name)
		return
	}
	if firstRunningHosted() != "" {
		fail(w, http.StatusConflict, "stop the profile before changing debug mode")
		return
	}

	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}

	setMu.Lock()
	set := loadModSet()
	found := false
	for i := range set.Mods {
		if set.Mods[i].Name != debugMod {
			continue
		}
		set.Mods[i].Enabled = body.Enabled
		found = true
		break
	}
	if !found {
		setMu.Unlock()
		fail(w, http.StatusConflict, "the debug mod is not in the profile's set")
		return
	}
	err := saveModSet(set)
	setMu.Unlock()
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not save debug mode: %s", err)
		return
	}

	// The set changed while the profile is stopped; hand it to the node(s) now so the
	// switch is real before the next start.
	if activeProfileIsSingle() {
		if node, ok := singleNode(); ok {
			if err := pushSingleMods(node); err != nil {
				fail(w, http.StatusConflict, "debug mode was saved but the node did not take it: %s", err)
				return
			}
		}
	} else {
		pushFleetMods()
	}

	WriteResponse(w, map[string]any{"profile": name, "debug_mode": body.Enabled})
}

func ProfileDebugActionHandler(w http.ResponseWriter, r *http.Request) {
	name := muxVar(r, "profile")
	if !hasActiveProfile() || activeProfile().Name != name {
		fail(w, http.StatusConflict, "open %s before running a debug action", name)
		return
	}
	if !debugModeEnabled() {
		fail(w, http.StatusConflict, "debug mode is off; enable it while the profile is stopped")
		return
	}

	var body struct {
		Action string `json:"action"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}
	if activeProfileIsSingle() {
		fail(w, http.StatusBadRequest, "there are no fleet debug actions for a Single Server profile")
		return
	}
	if body.Action != "connector-sync" {
		fail(w, http.StatusBadRequest, "unknown debug action %q", body.Action)
		return
	}
	if id := firstRunningHosted(); id == "" {
		fail(w, http.StatusConflict, "start the fleet before running a full connector sync")
		return
	}

	// Use the debug mod as the operator channel for a preflight. The actual
	// reconciliation stays in the manager, where every connector operation lives.
	for _, node := range registry.Hosted() {
		if !isRunning(node.ID) {
			continue
		}
		if _, err := debugModCall(node, "probe", "ping", map[string]any{}); err != nil {
			log.Printf("debug action: %s preflight: %v", node.ID, err)
		}
	}

	// The action is implemented here, not in the mod. The debug mod is loaded and its
	// mode is the operator gate; the actual reconciliation stays in the manager where
	// every other connector operation lives.
	report := runStartupSync("", true, "")
	WriteResponse(w, map[string]any{
		"action":    body.Action,
		"planets":   report.Planets,
		"actions":   report.Actions,
		"written":   report.Written,
		"failed":    report.Failed,
		"conflicts": report.Conflicts,
		"failures":  report.Failures,
		"details":   report.Details,
		"at":        time.Now().UTC(),
	})
}

func debugModeEnabled() bool {
	set := loadModSet()
	for _, mod := range set.Mods {
		if mod.Name == debugMod {
			return mod.Enabled
		}
	}
	return false
}

// debugModCall is the manager's generic path into the standalone debug mod. The node's
// /call route turns this into the mod's hidden RPC command; actions that need a
// server-side probe use this rather than growing project-specific functions in the mod.
func debugModCall(node nodes.Node, namespace, operation string, args map[string]any) (string, error) {
	var result map[string]any
	err := registry.Post(node, "/call", map[string]any{
		"mod":  debugMod,
		"fn":   "invoke",
		"args": []any{namespace, operation, args},
	}, &result, nodes.WriteTimeout)
	if err != nil {
		return "", fmt.Errorf("%s debug call %s/%s: %w", node.ID, namespace, operation, err)
	}
	return fmt.Sprint(result["output"]), nil
}
