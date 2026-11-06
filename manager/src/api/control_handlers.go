package api

import (
	"encoding/json"
	"net/http"
)

// Control is the only surface that starts a world. The commands are explicit and profile
// scoped in the body, so a caller cannot accidentally start "whatever is active" after a
// profile switch in another tab.

func ControlHandler(w http.ResponseWriter, r *http.Request) {
	WriteResponse(w, buildControlStatus())
}

func ControlStartHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Profile string `json:"profile"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if !hasActiveProfile() {
		fail(w, http.StatusConflict, "no profile is selected; import or select one in Profile first")
		return
	}
	if body.Profile != "" && body.Profile != activeProfile().Name {
		fail(w, http.StatusConflict, "profile %q is not active; select it before starting", body.Profile)
		return
	}
	if firstRunningHosted() != "" {
		fail(w, http.StatusConflict, "the fleet is already running")
		return
	}
	if activeProfileIsSingle() {
		startSingleProfile(w)
		return
	}
	FleetStartHandler(w, r)
}

func ControlSaveHandler(w http.ResponseWriter, r *http.Request) {
	if !hasActiveProfile() {
		fail(w, http.StatusConflict, "no profile is selected")
		return
	}
	if activeProfileIsSingle() {
		saveSingleProfile(w, false)
		return
	}
	FleetSaveNowHandler(w, r)
}

func ControlSaveAndStopHandler(w http.ResponseWriter, r *http.Request) {
	if !hasActiveProfile() {
		fail(w, http.StatusConflict, "no profile is selected")
		return
	}
	if activeProfileIsSingle() {
		saveSingleProfile(w, true)
		return
	}
	FleetSaveAndStopHandler(w, r)
}

func ControlStopHandler(w http.ResponseWriter, r *http.Request) {
	if activeProfileIsSingle() {
		stopSingleProfile(w, false)
		return
	}
	FleetStopHandler(w, r)
}

func ControlKillHandler(w http.ResponseWriter, r *http.Request) {
	if activeProfileIsSingle() {
		stopSingleProfile(w, true)
		return
	}
	FleetKillHandler(w, r)
}

// ProfileStatusHandler is the non-mutating server board for one profile. An inactive profile
// only has disk facts; live rows belong to the active world.
func ProfileStatusHandler(w http.ResponseWriter, r *http.Request) {
	name := muxVar(r, "profile")
	summary, found := profileByName(name)
	if !found {
		fail(w, http.StatusNotFound, "no profile called %q", name)
		return
	}

	status := buildControlStatus()
	if !hasActiveProfile() || activeProfile().Name != name {
		WriteResponse(w, map[string]any{
			"profile":    summary,
			"active":     false,
			"not_active": true,
			"status":     "not-active",
			"detail":     "This profile is not active. Open it in Profile to make it active.",
			"servers":    []FleetServerStatus{},
			"memory":     status.Memory,
		})
		return
	}

	WriteResponse(w, map[string]any{
		"profile":    summary,
		"active":     true,
		"not_active": false,
		"status":     status.State,
		"label":      status.Label,
		"detail":     status.Detail,
		"servers":    status.Servers,
		"memory":     status.Memory,
		"save":       status.Save,
		"conversion": status.Conversion,
		"updated_at": status.UpdatedAt,
	})
}
