package api

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// Server heartbeats and the status pushed back to every server.
//
// The mod sends one heartbeat a second: its tick, speed, connected players and version.
// UPS is derived here from tick deltas over wall time; a game at speed 0.5 legitimately
// reports about 30, and the window shows that raw number. A server never heard from is
// unknown, not offline: the status payload omits online, and the mod clears the field.

type serverHeartbeat struct {
	lastSeen     time.Time
	lastTick     uint64
	lastTickWall time.Time
	ups          *float64
	players      int
	names        []string
	version      string
	speed        float64
	// started is when the manager started this server process, if it knows. A nil zero
	// time means it does not, and uptime is left out.
	started time.Time
}

type statusPayload struct {
	Online        *bool    `json:"online,omitempty"`
	Players       *int     `json:"players,omitempty"`
	PlayerNames   []string `json:"player_names,omitempty"`
	UPS           *float64 `json:"ups,omitempty"`
	Version       string   `json:"version,omitempty"`
	UptimeSeconds *float64 `json:"uptime_seconds,omitempty"`
	Description   string   `json:"description,omitempty"`
}

var (
	statusMu       sync.Mutex
	heartbeats     = map[string]*serverHeartbeat{}
	statusInFlight = map[string]bool{}
	statusSig      = map[string]string{}
	statusAt       = map[string]time.Time{}
	statusWake     = make(chan struct{}, 1)
)

func getHeartbeat(id string) *serverHeartbeat {
	h := heartbeats[id]
	if h == nil {
		h = &serverHeartbeat{}
		heartbeats[id] = h
	}
	return h
}

// markStarted records the manager's start of a server process, so uptime is real. If the
// manager never says so, uptime stays absent.
func markStarted(id string) {
	statusMu.Lock()
	defer statusMu.Unlock()
	h := getHeartbeat(id)
	h.started = time.Now()
	h.ups = nil
	h.lastTick = 0
	h.lastTickWall = time.Time{}
}

func handleServerHeartbeat(raw []byte) {
	var event struct {
		Instance string   `json:"instance"`
		Tick     uint64   `json:"tick"`
		Speed    float64  `json:"speed"`
		Players  int      `json:"players"`
		Names    []string `json:"player_names"`
		Version  string   `json:"version"`
	}
	if err := json.Unmarshal(raw, &event); err != nil || event.Instance == "" {
		return
	}

	now := time.Now()
	statusMu.Lock()
	defer statusMu.Unlock()
	h := getHeartbeat(event.Instance)

	if h.lastTick != 0 && event.Tick > h.lastTick && !h.lastTickWall.IsZero() {
		if seconds := now.Sub(h.lastTickWall).Seconds(); seconds > 0 {
			instant := float64(event.Tick-h.lastTick) / seconds
			if h.ups == nil {
				h.ups = &instant
			} else {
				smoothed := *h.ups*0.7 + instant*0.3
				h.ups = &smoothed
			}
		}
	}
	// A lower tick is a new process. The manager's start marker is not guaranteed to have
	// arrived first, so the heartbeat is the authoritative restart signal.
	if h.lastTick != 0 && event.Tick < h.lastTick {
		h.ups = nil
		h.started = now
	}

	h.lastSeen = now
	h.lastTick = event.Tick
	h.lastTickWall = now
	h.players = event.Players
	h.names = append([]string(nil), event.Names...)
	h.version = event.Version
	h.speed = event.Speed
}

// statusIsOnline returns nil when the server has never been heard from, true within five
// seconds of its last heartbeat, and false after that.
func statusIsOnline(id string) *bool {
	statusMu.Lock()
	defer statusMu.Unlock()
	h := heartbeats[id]
	if h == nil || h.lastSeen.IsZero() {
		return nil
	}
	online := time.Since(h.lastSeen) <= 5*time.Second
	return &online
}

func statusOnline(id string) bool {
	online := statusIsOnline(id)
	return online != nil && *online
}

func statusPayloadFor(id string) statusPayload {
	now := time.Now()
	statusMu.Lock()
	defer statusMu.Unlock()

	var out statusPayload
	h := heartbeats[id]
	if h == nil || h.lastSeen.IsZero() {
		return out
	}

	online := now.Sub(h.lastSeen) <= 5*time.Second
	out.Online = &online
	players := h.players
	out.Players = &players
	out.PlayerNames = append([]string(nil), h.names...)
	if h.ups != nil {
		ups := *h.ups
		out.UPS = &ups
	}
	out.Version = h.version
	if !h.started.IsZero() {
		uptime := now.Sub(h.started).Seconds()
		out.UptimeSeconds = &uptime
	}
	return out
}

// statusSignature is the part that must be pushed as soon as it changes. UPS and uptime
// are excluded: they move constantly and are sent on the five-second budget instead.
func statusSignature(p statusPayload) string {
	p.UPS = nil
	p.UptimeSeconds = nil
	raw, _ := json.Marshal(p)
	return string(raw)
}

func pushTarget(target nodes.Node, instances []string, force bool) {
	statusMu.Lock()
	if statusInFlight[target.ID] {
		statusMu.Unlock()
		return
	}
	statusInFlight[target.ID] = true
	statusMu.Unlock()

	defer func() {
		statusMu.Lock()
		delete(statusInFlight, target.ID)
		statusMu.Unlock()
	}()

	now := time.Now()
	for _, id := range instances {
		payload := statusPayloadFor(id)
		signature := statusSignature(payload)

		key := target.ID + "|" + id
		statusMu.Lock()
		last := statusSig[key]
		at := statusAt[key]
		statusMu.Unlock()

		changed := signature != last
		if !force && !changed && now.Sub(at) < 5*time.Second {
			continue
		}

		if _, err := callMod(target, "set_server_status", id, payload); err != nil {
			log.Printf("status: %s <- %s failed: %v", target.ID, id, err)
			continue
		}

		statusMu.Lock()
		statusSig[key] = signature
		statusAt[key] = now
		statusMu.Unlock()
	}
}

func pushStatuses(force bool) {
	if registry == nil {
		return
	}
	instances := registry.List()
	ids := make([]string, 0, len(instances))
	for _, node := range instances {
		ids = append(ids, node.ID)
	}
	for _, target := range registry.Hosted() {
		if !statusOnline(target.ID) {
			continue
		}
		go pushTarget(target, ids, force)
	}
}

func startStatusPush() {
	safego.Go("server status push", func() {
		ticker := time.NewTicker(2 * time.Second)
		for {
			select {
			case <-ticker.C:
				pushStatuses(false)
			case <-statusWake:
				pushStatuses(true)
			}
		}
	})
}

func requestStatusPush() {
	select {
	case statusWake <- struct{}{}:
	default:
	}
}
