package api

import (
	"net/http"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// A single-server profile is ordinary Factorio: one instance, its own save, no fleet
// conversion and no connector. The nauvis slot is that one instance.
const singleNodeID = "nauvis"

func singleNode() (nodes.Node, bool) {
	return registry.Get(singleNodeID)
}

func startSingleProfile(w http.ResponseWriter) {
	node, ok := singleNode()
	if !ok {
		fail(w, http.StatusConflict, "the single-server slot %q is not configured", singleNodeID)
		return
	}
	if isRunning(node.ID) {
		fail(w, http.StatusConflict, "%s is already running", node.ID)
		return
	}

	version := node.Version
	if version == "" {
		version = currentFleetVersion()
	}
	payload := map[string]string{"save": singleNodeID + ".zip"}
	if version != "" {
		payload["version"] = version
	}

	// Deliberately no pushFleetMods, topology push or fleet unpause: there is no fleet
	// here and the profile carries no connector.
	if err := registry.Post(node, "/start", payload, nil, nodes.LifecycleTimeout); err != nil {
		fail(w, http.StatusConflict, "could not start %s: %s", node.ID, err)
		return
	}

	setExpected(node.ID, "running")
	markStarted(node.ID)
	noteSessionStart()
	WriteResponse(w, map[string]any{"started": map[string]string{node.ID: "ok"}})
}

// stopSingleProfile stops the one world. FleetStop's all-slot answer is misleading here:
// the other slots are not part of this profile.
func stopSingleProfile(w http.ResponseWriter, kill bool) {
	node, ok := singleNode()
	if !ok {
		fail(w, http.StatusConflict, "the single-server slot %q is not configured", singleNodeID)
		return
	}
	if !isRunning(node.ID) {
		WriteResponse(w, map[string]any{"stopped": map[string]string{node.ID: "not running"}})
		return
	}

	action := "/stop"
	if kill {
		action = "/kill"
	}
	said := "ok"
	if err := registry.Post(node, action, map[string]string{}, nil, nodes.LifecycleTimeout); err != nil {
		said = err.Error()
	}
	if action == "/kill" || said == "ok" {
		setExpected(node.ID, "stopped")
	}
	WriteResponse(w, map[string]any{"stopped": map[string]string{node.ID: said}})
}

// saveSingleProfile saves the one live world. With stop set it then kills the instance,
// matching the fleet's save-and-stop behaviour.
func saveSingleProfile(w http.ResponseWriter, stop bool) {
	node, ok := singleNode()
	if !ok {
		fail(w, http.StatusConflict, "the single-server slot %q is not configured", singleNodeID)
		return
	}
	if !isRunning(node.ID) {
		fail(w, http.StatusConflict, "%s is not running", node.ID)
		return
	}

	if err := saveNodeLive(node); err != nil {
		fail(w, http.StatusBadGateway, "%s", err)
		return
	}

	schedule := loadSaveSchedule()
	schedule.LastSavedAt = time.Now()
	schedule.LastArchive = singleNodeID + ".zip"
	if err := storeSaveSchedule(schedule); err != nil {
		fail(w, http.StatusInternalServerError, "%s", err)
		return
	}

	if !stop {
		WriteResponse(w, map[string]any{"saved": singleNodeID + ".zip", "last_saved_at": schedule.LastSavedAt, "verified": true})
		return
	}

	if err := registry.Post(node, "/kill", map[string]string{}, nil, nodes.WriteTimeout); err != nil {
		fail(w, http.StatusBadGateway, "saved, but could not stop %s: %s", node.ID, err)
		return
	}
	setExpected(node.ID, "stopped")
	WriteResponse(w, map[string]any{
		"saved":         singleNodeID + ".zip",
		"last_saved_at": schedule.LastSavedAt,
		"stopped":       map[string]string{node.ID: "ok"},
	})
}
