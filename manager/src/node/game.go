package node

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/OpenFactorioServerManager/factorio-server-manager/udpnet"
)

// The mod's interface, from this side.
//
// The mod is an interface to Lua and holds no policy, so this is deliberately
// thin: build the payload, send it through the mod's own command, hand back
// whatever it printed.
//
// The mod's command is used rather than `/c remote.call(...)` on purpose. `/c` is
// a *script* command: it permanently marks the save as cheated and it echoes into
// the chat, so a manager polling every few seconds would fill the screen of
// anyone playing. A mod's own command does neither.

const modInterface = "server-connector"

// decodeFirst decodes the first JSON value in raw and ignores trailing data. RCON
// can append a second value to a mod's answer; requiring the whole string to be one
// object made telemetry and research reads fail with "invalid character '{' after
// top-level value".
func decodeFirst(raw string, into any) error {
	return json.NewDecoder(strings.NewReader(raw)).Decode(into)
}

// rconCommand runs one line. It must be called from the loop.
func (n *Node) rconCommand(command string) (string, error) {
	return n.game.send(command)
}

// modCall invokes one of the mod's calls. It must be called from the loop.
func (n *Node) modCall(fn string, args ...any) (string, error) {
	return n.modCallOn(modInterface, fn, args...)
}

// modCallOn runs one call against a named mod. The manager drives the private converter
// through this: the node is the way into the game, and which mod is asked is the manager's
// decision, not a name baked in here.
func (n *Node) modCallOn(mod, fn string, args ...any) (string, error) {
	if mod == modInterface {
		raw, err := (udpnet.Client{Port: n.luaUDPPort}).Call(fn, args...)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	}

	payload, err := json.Marshal(map[string]any{"fn": fn, "args": args})
	if err != nil {
		return "", err
	}

	out, err := n.rconCommand(fmt.Sprintf("/%s-call %s", mod, payload))
	if err != nil {
		return "", err
	}

	// An RCON round trip succeeds even when the Lua inside it did nothing useful,
	// so a reply that says it failed is the failure -- "no error" is not the same
	// as "the mod did it".
	var envelope struct {
		OK    *bool  `json:"ok"`
		Error string `json:"error"`
	}
	if err := decodeFirst(out, &envelope); err == nil && envelope.OK != nil && !*envelope.OK {
		if envelope.Error != "" {
			return out, fmt.Errorf("mod refused %s: %s", fn, envelope.Error)
		}
		return out, fmt.Errorf("mod refused %s", fn)
	}

	return out, nil
}

// The mod cannot push: it has no network, and it only runs when the game calls
// it. So the in-game events it cannot avoid seeing are queued in Lua, drained
// here on every housekeeping pass, and buffered until the manager asks for them.
//
// Two buffers rather than one, because they answer different questions: the
// mod's queue is bounded and must be drained or it drops the oldest, while this
// one is what the manager actually reads.

type Event struct {
	Kind    string `json:"kind"`
	Player  string `json:"player,omitempty"`
	Surface string `json:"surface,omitempty"`
	Body    string `json:"body,omitempty"`
	Tech    string `json:"tech,omitempty"`
	Tick    uint64 `json:"tick,omitempty"`
}

type eventBuffer struct {
	mu     sync.Mutex
	events []Event
}

func (n *Node) drainIntoEvents() {
	raw, err := n.modCall("drain_events")
	if err != nil {
		return
	}

	// An empty queue comes back as {} and a populated one as [], because
	// table_to_json cannot tell an empty table from an empty array.
	var list []Event
	if err := decodeFirst(raw, &list); err != nil {
		var keyed map[string]Event
		if err := decodeFirst(raw, &keyed); err != nil {
			return
		}
		for _, event := range keyed {
			list = append(list, event)
		}
	}

	if len(list) == 0 {
		return
	}

	n.events.mu.Lock()
	defer n.events.mu.Unlock()

	n.events.events = append(n.events.events, list...)

	// Bounded: an event nobody reads must not grow without limit either.
	if overflow := len(n.events.events) - maxBufferedEvents; overflow > 0 {
		n.events.events = n.events.events[overflow:]
	}
}

// takeEvents hands the manager everything since its last read, and clears it.
func (n *Node) takeEvents() []Event {
	n.events.mu.Lock()
	defer n.events.mu.Unlock()

	out := n.events.events
	n.events.events = nil
	if out == nil {
		out = []Event{}
	}
	return out
}

func (n *Node) eventCount() int {
	n.events.mu.Lock()
	defer n.events.mu.Unlock()
	return len(n.events.events)
}

const maxBufferedEvents = 512
