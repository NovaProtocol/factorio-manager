// Package udpnet is the Go half of the __udp-net__ wire protocol.
//
// It is deliberately narrow: a node sends one RPC and waits for its reply. Events
// from the game still go to the manager's own listener; this client is only the
// manager→game command path.
package udpnet

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
	"time"
)

const (
	version      = 1
	maxDatagram  = 16 * 1024
	defaultWait  = 3 * time.Second
	defaultTries = 3
)

var requestSeq atomic.Uint64

type envelope struct {
	V         int             `json:"v,omitempty"`
	Kind      string          `json:"kind"`
	ID        string          `json:"id,omitempty"`
	Fn        string          `json:"fn,omitempty"`
	Args      []any           `json:"args,omitempty"`
	ReplyTo   int             `json:"reply_to,omitempty"`
	OK        *bool           `json:"ok,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
	From      string          `json:"from,omitempty"`
	FromEpoch string          `json:"from_epoch,omitempty"`
	Part      int             `json:"part,omitempty"`
	Parts     int             `json:"parts,omitempty"`
	Total     int             `json:"total,omitempty"`
	Checksum  uint32          `json:"checksum,omitempty"`
	Data      string          `json:"data,omitempty"`
}

type Client struct {
	Port     int
	Timeout  time.Duration
	Attempts int
}

func (c Client) wait() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return defaultWait
}

func (c Client) attempts() int {
	if c.Attempts > 0 {
		return c.Attempts
	}
	return defaultTries
}

func checksum(text string) uint32 {
	var value uint32
	for i := 0; i < len(text); i++ {
		value = value*31 + uint32(text[i])
	}
	return value
}

func (c Client) Call(fn string, args ...any) (json.RawMessage, error) {
	if c.Port <= 0 || c.Port > 65535 {
		return nil, fmt.Errorf("udp-net: invalid port %d", c.Port)
	}
	if args == nil {
		args = []any{}
	}

	id := "mgr-" + strconv.FormatUint(requestSeq.Add(1), 10) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	request := envelope{V: version, Kind: "rpc", ID: id, Fn: fn, Args: args}
	raw, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxDatagram {
		return nil, fmt.Errorf("udp-net: request %s is too large (%d bytes)", fn, len(raw))
	}

	var last error
	for attempt := 0; attempt < c.attempts(); attempt++ {
		reply, err := c.roundTrip(raw, id)
		if err == nil {
			return reply, nil
		}
		last = err
	}
	return nil, last
}

func (c Client) roundTrip(request []byte, id string) (json.RawMessage, error) {
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: c.Port}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		return nil, fmt.Errorf("udp-net: dial %s: %w", addr, err)
	}
	defer conn.Close()

	// The game normally echoes to event.source_port, but some builds do not expose
	// that field to Lua. Carry the sender's ephemeral port explicitly so a reply can
	// never fall back to the game's own 8999 listener.
	if local, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		var requestEnvelope envelope
		if err := json.Unmarshal(request, &requestEnvelope); err == nil {
			requestEnvelope.ReplyTo = local.Port
			if encoded, encodeErr := json.Marshal(requestEnvelope); encodeErr == nil {
				request = encoded
			}
		}
	}

	if err := conn.SetDeadline(time.Now().Add(c.wait())); err != nil {
		return nil, err
	}
	if _, err := conn.Write(request); err != nil {
		return nil, fmt.Errorf("udp-net: write: %w", err)
	}

	parts := map[int]string{}
	expected := 0
	total := 0
	var expectedChecksum uint32
	buf := make([]byte, 64*1024)

	for {
		n, err := conn.Read(buf)
		if err != nil {
			return nil, fmt.Errorf("udp-net: read: %w", err)
		}
		var msg envelope
		if err := json.Unmarshal(buf[:n], &msg); err != nil {
			continue
		}

		if msg.Kind == "udp_chunk" {
			if msg.ID != id {
				continue
			}
			if msg.Parts < 1 || msg.Part < 1 || msg.Part > msg.Parts {
				continue
			}
			parts[msg.Part] = msg.Data
			expected = msg.Parts
			total = msg.Total
			expectedChecksum = msg.Checksum
			if len(parts) < expected {
				continue
			}
			var joined []byte
			for index := 1; index <= expected; index++ {
				part, ok := parts[index]
				if !ok {
					joined = nil
					break
				}
				joined = append(joined, []byte(part)...)
			}
			if joined == nil {
				continue
			}
			if total > 0 && len(joined) != total {
				return nil, fmt.Errorf("udp-net: chunk length mismatch")
			}
			if expectedChecksum != 0 && checksum(string(joined)) != expectedChecksum {
				return nil, fmt.Errorf("udp-net: chunk checksum mismatch")
			}
			if err := json.Unmarshal(joined, &msg); err != nil {
				return nil, fmt.Errorf("udp-net: decode chunked reply: %w", err)
			}
		}

		if msg.ID != id || msg.Kind != "rpc_reply" {
			continue
		}
		if msg.OK != nil && !*msg.OK {
			if msg.Error == "" {
				return nil, fmt.Errorf("udp-net: %s refused", id)
			}
			return nil, fmt.Errorf("udp-net: %s", msg.Error)
		}
		if len(msg.Result) == 0 {
			return json.RawMessage("{}"), nil
		}
		return msg.Result, nil
	}
}
