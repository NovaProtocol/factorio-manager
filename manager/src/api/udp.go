package api

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Server-side events from the mod, over localhost UDP.
//
// The mod cannot make an HTTP request; it can only write a log line or, with
// --enable-lua-udp, send a datagram to localhost. In the one-container layout the manager
// is in that same network namespace, so this listener is where a platform docking lands.
// It is a push from the game, not a poll.
const defaultLuaUDPPort = "8999"

type FleetEvent struct {
	Instance string          `json:"instance"`
	Kind     string          `json:"kind"`
	At       time.Time       `json:"at"`
	Payload  json.RawMessage `json:"payload"`
}

var (
	fleetEventsMu sync.Mutex
	fleetEvents   []FleetEvent

	// The newest continuous payloads, for the API: platform positions (space server only)
	// and the research delta/state.
	platformPositions json.RawMessage
	researchUpdate    json.RawMessage
)

const maxFleetEvents = 256

// StartLuaUDP reads datagrams from the mod and keeps the last events for the API.
func StartLuaUDP() {
	port := os.Getenv("LUA_UDP_PORT")
	if port == "" {
		port = defaultLuaUDPPort
	}

	addr, err := net.ResolveUDPAddr("udp", "127.0.0.1:"+port)
	if err != nil {
		log.Printf("lua udp: bad address %s: %v", port, err)
		return
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		log.Printf("lua udp: cannot listen on %s: %v", addr, err)
		return
	}

	log.Printf("lua udp: listening on %s for server-side events", addr)

	// The store that turns the platform pushes into a durable picture, so the interface
	// still shows the fleet after a manager restart.
	startPlatformStore()
	startStatusPush()

	// The old round-robin cargo sweep is retired: connector cargo is a delta carried by pod
	// events, and the startup reconcile closes the rest. startCargoSweep stays compiled for
	// the record but is not started.

	// The platform stream is continuous (10 Hz metadata from every server, positions at
	// 2 Hz, hub pages), so a reader that does the work inline falls behind and the kernel
	// drops datagrams: the manager's socket had 1284 drops, which is why a hub edit's
	// platform_requests event never arrived and the copies were never updated.
	//
	// Make the receive buffer large and let the reader do nothing but copy and enqueue.
	// One worker keeps the order; the queue absorbs the bursts.
	if err := conn.SetReadBuffer(8 << 20); err != nil {
		log.Printf("lua udp: could not grow the receive buffer: %v", err)
	}

	queue := make(chan []byte, 8192)
	safeGo("lua udp worker", func() {
		for raw := range queue {
			handleLuaUDP(raw)
		}
	})

	safeGo("lua udp reader", func() {
		buf := make([]byte, 64*1024)
		lastDrop := time.Time{}
		for {
			n, _, err := conn.ReadFromUDP(buf)
			if err != nil {
				log.Printf("lua udp: read failed: %v", err)
				close(queue)
				return
			}
			raw := make([]byte, n)
			copy(raw, buf[:n])
			select {
			case queue <- raw:
			default:
				if time.Since(lastDrop) > time.Minute {
					lastDrop = time.Now()
					log.Printf("lua udp: queue full, dropped a datagram (worker behind)")
				}
			}
		}
	})
}

func handleLuaUDP(raw []byte) {
	// The platform kinds are stored and diffed by their own path; the event log below
	// still keeps every datagram, because a debugging view wants the raw pushes too.
	handlePlatformUDP(raw)

	// The datagram is the flat payload with a `kind` field, not an envelope with a nested
	// payload. Keep the whole raw datagram as the payload so the API returns exactly what
	// the game sent.
	var head struct {
		Instance string `json:"instance"`
		Kind     string `json:"kind"`
	}
	if err := json.Unmarshal(raw, &head); err != nil || head.Kind == "" {
		return
	}

	// Heartbeats arrive every second. They are state for the status push, not event-ring
	// entries: a ring filled with heartbeats would evict every join and research event.
	switch head.Kind {
	case "server_heartbeat":
		handleServerHeartbeat(raw)
		return
	case "server_menu_open":
		requestStatusPush()
	}
	// The platform stream is continuous (10 Hz metadata), so it is stored in the platform
	// store rather than the event ring. Putting it in the ring would evict every join and
	// research event within seconds. The position snapshot the existing page reads is the
	// one exception kept here.
	if strings.HasPrefix(head.Kind, "platform_") {
		if head.Kind == "platform_positions" {
			fleetEventsMu.Lock()
			platformPositions = append(json.RawMessage(nil), raw...)
			fleetEventsMu.Unlock()
		}
		return
	}

	event := FleetEvent{
		Instance: head.Instance,
		Kind:     head.Kind,
		At:       time.Now().UTC(),
		Payload:  append(json.RawMessage(nil), raw...),
	}

	fleetEventsMu.Lock()
	fleetEvents = append(fleetEvents, event)
	if overflow := len(fleetEvents) - maxFleetEvents; overflow > 0 {
		fleetEvents = fleetEvents[overflow:]
	}
	switch event.Kind {
	case "platform_positions":
		platformPositions = event.Payload
	case "research":
		researchUpdate = event.Payload
	}
	fleetEventsMu.Unlock()

	log.Printf("event udp: %s on %s", event.Kind, event.Instance)
}

// PlatformPositionsHandler returns the last platform position update from the space server.
func PlatformPositionsHandler(w http.ResponseWriter, r *http.Request) {
	fleetEventsMu.Lock()
	out := platformPositions
	fleetEventsMu.Unlock()
	if len(out) == 0 {
		WriteResponse(w, map[string]any{"platforms": []any{}})
		return
	}
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	_, _ = w.Write(out)
}

// ResearchUpdateHandler returns the last research delta/state received over UDP.
func ResearchUpdateHandler(w http.ResponseWriter, r *http.Request) {
	fleetEventsMu.Lock()
	out := researchUpdate
	fleetEventsMu.Unlock()
	if len(out) == 0 {
		WriteResponse(w, map[string]any{})
		return
	}
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	_, _ = w.Write(out)
}

// FleetEventsHandler returns the server-side events received over UDP.
func FleetEventsHandler(w http.ResponseWriter, r *http.Request) {
	fleetEventsMu.Lock()
	out := make([]FleetEvent, len(fleetEvents))
	copy(out, fleetEvents)
	fleetEventsMu.Unlock()

	WriteResponse(w, out)
}
