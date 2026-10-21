package converter

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// How long one command waits for its first reply. Long enough for a surface count on a real
// world -- the converter counts millions of entities before answering `start` -- and short
// enough that a genuinely dead instance is still reported as a failure rather than a hang.
const rconCommandDeadline = 15 * time.Minute

// A Source-protocol RCON client, held for the life of one conversion. The manager owns this
// connection because it owns the instance; no node is involved.
type rconConn struct {
	conn     net.Conn
	password string
}

func dialRcon(port int, password string, timeout time.Duration, cancelled func() bool, exited <-chan struct{}) (*rconConn, error) {
	deadline := time.Now().Add(timeout)
	for {
		// A cancel has to land while the instance is still coming up, not only after it
		// does: waiting here is the longest part of a launch, and a stop button that does
		// nothing for ten minutes is a stop button that does not work.
		if cancelled != nil && cancelled() {
			return nil, ErrCancelled
		}

		// A game that has already exited is never going to open the port. Without this the
		// manager waits out the whole timeout for a mod error the log has known about for
		// ten minutes.
		select {
		case <-exited:
			return nil, fmt.Errorf("the conversion instance exited before it answered on rcon")
		default:
		}

		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 2*time.Second)
		if err == nil {
			client := &rconConn{conn: conn, password: password}
			if err := client.auth(); err == nil {
				return client, nil
			}
			_ = conn.Close()
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the conversion instance never answered on rcon")
		}
		time.Sleep(time.Second)
	}
}

func (r *rconConn) auth() error {
	if _, err := r.conn.Write(packet(1, rconTypeAuth, r.password)); err != nil {
		return err
	}
	id, _, _, err := readPacket(r.conn, 10*time.Second)
	if err != nil {
		return err
	}
	if id == -1 {
		return fmt.Errorf("rcon authentication failed")
	}
	return nil
}

func packet(id, kind int32, body string) []byte {
	payload := append([]byte(body), 0x00, 0x00)
	buf := make([]byte, 12+len(payload))
	binary.LittleEndian.PutUint32(buf[0:], uint32(len(payload)+8))
	binary.LittleEndian.PutUint32(buf[4:], uint32(id))
	binary.LittleEndian.PutUint32(buf[8:], uint32(kind))
	copy(buf[12:], payload)
	return buf
}

func readPacket(conn net.Conn, timeout time.Duration) (id, kind int32, body string, err error) {
	if err := conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return 0, 0, "", err
	}
	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return 0, 0, "", err
	}
	length := int(binary.LittleEndian.Uint32(header))
	if length < 8 {
		return 0, 0, "", fmt.Errorf("rcon: short packet (%d)", length)
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(conn, data); err != nil {
		return 0, 0, "", err
	}
	id = int32(binary.LittleEndian.Uint32(data[0:]))
	kind = int32(binary.LittleEndian.Uint32(data[4:]))
	body = strings.TrimRight(string(data[8:]), "\x00")
	return id, kind, body, nil
}

func (r *rconConn) command(text string) ([]string, error) {
	if _, err := r.conn.Write(packet(2, rconTypeCommand, text)); err != nil {
		return nil, err
	}

	// A busy instance answers late, not never. The converter counts a whole surface before
	// it answers `start` -- millions of entities, tens of seconds -- and a quiet first
	// moment is not a refusal. So the first reply is waited for up to the deadline instead
	// of being abandoned; answers after that arrive in a burst and are read as usual.
	deadline := time.Now().Add(rconCommandDeadline)

	var parts []string
	first := true
	for {
		timeout := rconQuietWindow
		if first {
			if remaining := time.Until(deadline); remaining > 0 {
				timeout = remaining
			}
		}
		_, kind, body, err := readPacket(r.conn, timeout)
		if err != nil {
			if len(parts) == 0 {
				if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
					return nil, fmt.Errorf("the instance did not answer %q within %s",
						text, rconCommandDeadline)
				}
				return nil, err
			}
			break
		}
		first = false
		if kind == rconTypeResponse && strings.TrimSpace(body) != "" {
			parts = append(parts, strings.TrimSpace(body))
		}
	}
	return parts, nil
}

// call asks one mod something and returns the last JSON object in the reply. The instance's
// own housekeeping shares this connection, so a reply can carry another line in front of it.
func (r *rconConn) call(mod, fn string, args ...any) (map[string]any, error) {
	payload, _ := json.Marshal(map[string]any{"fn": fn, "args": args})
	command := fmt.Sprintf("/%s-call %s", mod, payload)

	// A reply of nothing is not a refusal.
	//
	// While the instance is loading a large world -- and while it is stripping one -- it
	// answers later than any timeout worth setting, and an empty string is what arrives
	// instead. Giving up on that reports a failure where nothing went wrong, which is what
	// one conversion did after its world had already loaded. So it is asked again, a few
	// times, and only then treated as a real failure.
	var last error
	for attempt := 1; attempt <= 6; attempt++ {
		lines, err := r.command(command)
		if err != nil {
			last = err
		} else {
			var answer map[string]any
			for _, line := range lines {
				var candidate map[string]any
				if err := json.Unmarshal([]byte(line), &candidate); err == nil {
					answer = candidate
				}
			}
			if answer != nil {
				return answer, nil
			}
			last = fmt.Errorf("the converter answered %q", strings.Join(lines, " | "))
		}

		time.Sleep(2 * time.Second)
	}

	return nil, last
}

func (r *rconConn) report() (map[string]any, error) {
	lines, err := r.command(`/server-connector-call {"fn":"report"}`)
	if err != nil {
		return nil, err
	}
	var answer map[string]any
	for _, line := range lines {
		var candidate map[string]any
		if err := json.Unmarshal([]byte(line), &candidate); err == nil {
			if _, ok := candidate["tick"]; ok {
				answer = candidate
			}
		}
	}
	if answer == nil {
		return nil, fmt.Errorf("no tick in the report")
	}
	return answer, nil
}

func (r *rconConn) close() {
	if r.conn != nil {
		_ = r.conn.Close()
	}
}
