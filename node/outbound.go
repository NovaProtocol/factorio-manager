package main

import (
	"encoding/json"
	"strings"
)

// The mod's outbound channel: a marked line on the game's stdout.
//
// RCON stays what the node calls into the game (identity, topology, bodies, mirrors,
// research). Everything the mod knows without being asked -- telemetry, platforms, the
// events it saw -- is written as one line and parsed here, so it costs no RCON round trip
// and no script command.
const outboundMarker = "SCMOD|"

func (n *Node) applyOutbound(line string) {
	// The game prefixes every log line with "  18.902 Script @…: ", so the marker is not at
	// the start. Find it anywhere in the line.
	at := strings.Index(line, outboundMarker)
	if at < 0 {
		return
	}

	rest := line[at+len(outboundMarker):]
	kind, payload, ok := strings.Cut(rest, "|")
	if !ok {
		return
	}

	switch kind {
	case "report":
		telemetry, err := parseReport([]byte(payload))
		if err != nil {
			return
		}
		n.sampleTelemetry(&telemetry)
		n.state.mu.Lock()
		n.state.state.Telemetry = &telemetry
		n.state.mu.Unlock()

	case "platforms":
		n.state.mu.Lock()
		n.state.state.Platforms = json.RawMessage(payload)
		n.state.mu.Unlock()

	case "events":
		var list []Event
		if err := json.Unmarshal([]byte(payload), &list); err != nil {
			return
		}
		n.appendEvents(list)
	}
}

// appendEvents adds to the bounded buffer the manager reads.
func (n *Node) appendEvents(list []Event) {
	if len(list) == 0 {
		return
	}

	n.events.mu.Lock()
	defer n.events.mu.Unlock()

	n.events.events = append(n.events.events, list...)
	if overflow := len(n.events.events) - maxBufferedEvents; overflow > 0 {
		n.events.events = n.events.events[overflow:]
	}
}
