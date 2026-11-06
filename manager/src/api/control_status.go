package api

import (
	"sort"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// Status is an explicit statement about the world, not a boolean hidden in a button. The UI
// labels every state; Crashed and Stopped are never the same colour or sentence.

type FleetServerStatus struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Running    bool     `json:"running"`
	Identified bool     `json:"identified"`
	Expected   string   `json:"expected,omitempty"`
	State      string   `json:"state"`
	RAMMiB     float64  `json:"ram_mib"`
	UPS        *float64 `json:"ups,omitempty"`
	Speed      *float64 `json:"speed,omitempty"`
	Players    []string `json:"players,omitempty"`
	Tick       *uint64  `json:"tick,omitempty"`
	Paused     bool     `json:"paused"`
	Error      string   `json:"error,omitempty"`
	Address    string   `json:"address,omitempty"`
}

type ControlStatus struct {
	State      string              `json:"state"`
	Label      string              `json:"label"`
	Detail     string              `json:"detail"`
	Profile    *profile.Summary    `json:"profile,omitempty"`
	Profiles   []profile.Summary   `json:"profiles"`
	Servers    []FleetServerStatus `json:"servers"`
	Memory     MemoryInfo          `json:"memory"`
	Save       map[string]any      `json:"save"`
	Conversion map[string]any      `json:"conversion,omitempty"`
	UpdatedAt  time.Time           `json:"updated_at"`
}

func serverStatusFromBoard(state ServerState) FleetServerStatus {
	players := make([]string, 0, len(state.Players))
	for _, player := range state.Players {
		players = append(players, player.Name)
	}
	out := FleetServerStatus{
		ID:         state.ID,
		Name:       state.Name,
		Running:    state.Running,
		Identified: state.Identified,
		Expected:   state.Expected,
		RAMMiB:     state.RAMMiB,
		UPS:        state.UPS,
		Speed:      state.Speed,
		Players:    players,
		Tick:       state.Tick,
		Paused:     state.Paused,
		Error:      state.Error,
		Address:    state.DialAddress,
	}
	switch {
	case state.External:
		out.State = "external"
	case !state.Reachable && state.Expected == "running":
		out.State = "crashed"
	case state.Expected == "running" && !state.Running:
		out.State = "crashed"
	case state.Expected == "stopped" && state.Running:
		out.State = "stopping"
	case state.Running && !state.Identified:
		out.State = "starting"
	case state.Running:
		out.State = "working"
	default:
		out.State = "stopped"
	}
	return out
}

func boardStatuses() []FleetServerStatus {
	boardMu.Lock()
	defer boardMu.Unlock()
	out := make([]FleetServerStatus, 0, len(board))
	for _, state := range board {
		out = append(out, serverStatusFromBoard(state))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func profileByName(name string) (profile.Summary, bool) {
	list, err := profile.List()
	if err != nil {
		return profile.Summary{}, false
	}
	for _, item := range list {
		if item.Name == name {
			return item, true
		}
	}
	return profile.Summary{}, false
}

func activeProfileSummary() *profile.Summary {
	if !hasActiveProfile() {
		return nil
	}
	summary, ok := profileByName(activeProfile().Name)
	if !ok {
		return nil
	}
	return &summary
}

func saveStateView() map[string]any {
	if !hasActiveProfile() {
		return map[string]any{
			"interval_minutes": 0, "retention": 10, "running": false,
			"seconds_since_save": 0,
		}
	}
	schedule := loadSaveSchedule()
	saveMu.Lock()
	running := saveRunning
	saveMu.Unlock()
	started := firstRunningHosted() != ""
	return map[string]any{
		"interval_minutes":   schedule.IntervalMinutes,
		"retention":          effectiveRetention(schedule.Retention),
		"last_saved_at":      schedule.LastSavedAt,
		"last_archive":       schedule.LastArchive,
		"session_started_at": schedule.SessionStartedAt,
		"seconds_since_save": secondsSinceSave(schedule, started),
		"running":            running,
	}
}

func buildControlStatus() ControlStatus {
	status := ControlStatus{
		Profiles:  []profile.Summary{},
		Servers:   []FleetServerStatus{},
		Memory:    hostMemory(),
		Save:      saveStateView(),
		UpdatedAt: time.Now().UTC(),
	}
	if list, err := profile.List(); err == nil {
		status.Profiles = list
	}
	status.Profile = activeProfileSummary()

	conversion.mu.Lock()
	conversionRunning := conversion.Running
	conversion.mu.Unlock()
	if conversionRunning {
		status.Conversion = conversion.snapshot()
	}

	if status.Profile == nil {
		status.State = "no-profile"
		status.Label = "No profile selected"
		status.Detail = "Import a world in Profile before starting the fleet."
		return status
	}

	status.Servers = boardStatuses()
	single := status.Profile.Type == profile.TypeSingle
	if single {
		// A single-server profile has exactly one game. The other slots are not part of
		// this world, so they must not make the page read Partial or Stopped.
		one := []FleetServerStatus{}
		for _, server := range status.Servers {
			if server.ID != singleNodeID {
				continue
			}
			// The one process is the whole save, not just the Nauvis surface. The node id
			// stays internal; the interface should not name a planet for a solo world.
			server.Name = "World"
			if server.Running {
				server.State = "working"
				server.Identified = true
			}
			one = append(one, server)
		}
		status.Servers = one
	}
	states := map[string]bool{}
	for _, server := range status.Servers {
		states[server.State] = true
	}

	allRunning := len(status.Servers) > 0
	for _, server := range status.Servers {
		if !server.Running {
			allRunning = false
			break
		}
	}

	switch {
	case conversionRunning:
		status.State = "converting"
		status.Label = "Converting"
		status.Detail = "The manager is preparing this profile; the fleet cannot start until it finishes."
	case states["crashed"]:
		status.State = "crashed"
		status.Label = "Crashed"
		status.Detail = "A server expected to be running is not. Check its log before starting again."
	case states["stopping"]:
		status.State = "stopping"
		status.Label = "Stopping"
		status.Detail = "Some servers are still finishing their stop."
	case allRunning:
		status.State = "working"
		status.Label = "Working"
		if single {
			status.Detail = "The single server is running."
		} else {
			status.Detail = "Every hosted server is running. Identity is still settling on any server marked starting."
		}
	case states["starting"]:
		status.State = "starting"
		status.Label = "Starting"
		if single {
			status.Detail = "The single server is coming up."
		} else {
			status.Detail = "The fleet is coming up and has not started every server yet."
		}
	case len(status.Servers) == 0 || allServersState(status.Servers, "stopped"):
		status.State = "stopped"
		status.Label = "Stopped"
		if single {
			status.Detail = "The single server is stopped intentionally."
		} else {
			status.Detail = "Every server is stopped intentionally."
		}
	default:
		status.State = "partial"
		status.Label = "Partial"
		status.Detail = "Some servers are running and some are not. Check the individual states."
	}
	return status
}

func allServersState(servers []FleetServerStatus, want string) bool {
	for _, server := range servers {
		if server.State != want {
			return false
		}
	}
	return true
}
