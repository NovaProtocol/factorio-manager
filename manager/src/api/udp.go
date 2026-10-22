package api

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os"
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
	safeGo("lua udp reader", func() {
		buf := make([]byte, 64*1024)
		for {
			n, _, err := conn.ReadFromUDP(buf)
			if err != nil {
				log.Printf("lua udp: read failed: %v", err)
				return
			}
			handleLuaUDP(buf[:n])
		}
	})
}

func handleLuaUDP(raw []byte) {
	var event FleetEvent
	if err := json.Unmarshal(raw, &event); err != nil || event.Kind == "" {
		return
	}
	event.At = time.Now().UTC()

	fleetEventsMu.Lock()
	fleetEvents = append(fleetEvents, event)
	if overflow := len(fleetEvents) - maxFleetEvents; overflow > 0 {
		fleetEvents = fleetEvents[overflow:]
	}
	fleetEventsMu.Unlock()

	log.Printf("event udp: %s on %s", event.Kind, event.Instance)
}

// FleetEventsHandler returns the server-side events received over UDP.
func FleetEventsHandler(w http.ResponseWriter, r *http.Request) {
	fleetEventsMu.Lock()
	out := make([]FleetEvent, len(fleetEvents))
	copy(out, fleetEvents)
	fleetEventsMu.Unlock()

	WriteResponse(w, out)
}
