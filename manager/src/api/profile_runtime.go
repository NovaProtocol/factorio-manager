package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// Profile-scoped runtime reads. Every one of these is a GET with no game write: the UI can
// show them to a read-only account, and a route that needs the fleet to be working says so
// explicitly instead of serving a half-empty page.

func runtimeProfileName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := muxVar(r, "profile")
	if !hasActiveProfile() {
		fail(w, http.StatusConflict, "no profile is selected")
		return "", false
	}
	if name != activeProfile().Name {
		fail(w, http.StatusConflict, "profile %q is not active", name)
		return "", false
	}
	if profileKind(name) == profile.TypeSingle {
		fail(w, http.StatusConflict, "runtime pages are unavailable for a Single Server profile")
		return "", false
	}
	status := buildControlStatus()
	running := len(status.Servers) > 0
	for _, server := range status.Servers {
		if !server.Running {
			running = false
			break
		}
	}
	if !running {
		fail(w, http.StatusConflict, "the fleet is not running; start it from Control first")
		return "", false
	}
	return name, true
}

func ProfileRuntimeResearchHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := runtimeProfileName(w, r); !ok {
		return
	}

	research.mu.Lock()
	view := research.view()
	research.mu.Unlock()

	var queue []string
	fleetEventsMu.Lock()
	if len(researchUpdate) > 0 {
		var update struct {
			Queue []string `json:"queue"`
		}
		_ = json.Unmarshal(researchUpdate, &update)
		queue = update.Queue
	}
	fleetEventsMu.Unlock()
	if queue == nil {
		queue = []string{}
	}

	WriteResponse(w, map[string]any{
		"current":      view.Current,
		"progress":     view.Progress,
		"researched":   view.Researched,
		"completed":    len(view.Researched),
		"queue":        queue,
		"planets":      view.Planets,
		"levels":       view.Levels,
		"history_note": "Factorio does not expose completion timestamps; this is the completed technology list.",
	})
}

func ProfileRuntimePlanetsHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := runtimeProfileName(w, r); !ok {
		return
	}
	WriteResponse(w, map[string]any{"servers": boardStatuses()})
}

type runtimePlayer struct {
	Name      string         `json:"name"`
	Server    string         `json:"server"`
	Online    bool           `json:"online"`
	Surface   string         `json:"surface,omitempty"`
	HasBody   bool           `json:"has_body"`
	Inventory []platformItem `json:"inventory"`
	Armor     []platformItem `json:"armor,omitempty"`
	Error     string         `json:"error,omitempty"`
}

func ProfileRuntimePlayersHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := runtimeProfileName(w, r); !ok {
		return
	}

	out := []runtimePlayer{}
	for _, state := range boardStatuses() {
		if !state.Running {
			continue
		}
		node, known := registry.Get(state.ID)
		if !known {
			continue
		}
		for _, name := range state.Players {
			player := runtimePlayer{Name: name, Server: state.ID, Online: true}
			raw, err := callMod(node, "player_detail", name)
			if err != nil {
				player.Error = err.Error()
				out = append(out, player)
				continue
			}
			var detail struct {
				Surface   string         `json:"surface"`
				HasBody   bool           `json:"has_body"`
				Inventory []platformItem `json:"inventory"`
				Armor     []platformItem `json:"armor"`
			}
			if err := json.Unmarshal(raw, &detail); err == nil {
				player.Surface = detail.Surface
				player.HasBody = detail.HasBody
				player.Inventory = detail.Inventory
				player.Armor = detail.Armor
			}
			out = append(out, player)
		}
	}
	WriteResponse(w, map[string]any{"players": out, "count": len(out)})
}

type runtimePlatform struct {
	Index    uint32   `json:"index"`
	Name     string   `json:"name"`
	Location string   `json:"location,omitempty"`
	Paused   bool     `json:"paused"`
	Bays     *int     `json:"bays,omitempty"`
	Weight   *float64 `json:"weight,omitempty"`
}

func ProfileRuntimePlatformsHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := runtimeProfileName(w, r); !ok {
		return
	}
	space, known := spaceInstance()
	if !known {
		fail(w, http.StatusConflict, "no space server in the fleet")
		return
	}
	raw, err := callMod(space, "platforms")
	if err != nil {
		fail(w, http.StatusBadGateway, "the space server did not answer: %s", err)
		return
	}
	var answer struct {
		Platforms []runtimePlatform `json:"platforms"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		fail(w, http.StatusBadGateway, "the platform list is unreadable: %s", err)
		return
	}
	if answer.Platforms == nil {
		answer.Platforms = []runtimePlatform{}
	}
	WriteResponse(w, map[string]any{"platforms": answer.Platforms, "count": len(answer.Platforms)})
}

func ProfileRuntimePlatformHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := runtimeProfileName(w, r); !ok {
		return
	}
	space, known := spaceInstance()
	if !known {
		fail(w, http.StatusConflict, "no space server in the fleet")
		return
	}
	index64, err := strconv.ParseUint(muxVar(r, "index"), 10, 32)
	if err != nil {
		fail(w, http.StatusBadRequest, "the platform index is not a number")
		return
	}
	raw, err := callMod(space, "platform_detail", uint32(index64))
	if err != nil {
		fail(w, http.StatusBadGateway, "the space server did not answer: %s", err)
		return
	}
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	_, _ = w.Write(raw)
}
