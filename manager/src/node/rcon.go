package node

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// A minimal Source-protocol RCON client, held open for the life of the node.
//
// One connection, not one per call. The previous build dialled and authenticated
// for every single command, which shows up in the game log as a new RCON session
// several times a minute. The loop is the only caller, so nothing here needs a
// lock and there is no way for two commands to be in flight at once.

const (
	rconTypeResponse = 0
	rconTypeCommand  = 2
	rconTypeAuth     = 3

	rconDialTimeout = 2 * time.Second
	rconReadTimeout = 2 * time.Second

	// The first packet of an answer is not the same wait as the gap between two packets.
	// A conversion runs the game at a few UPS and a command is only serviced on a tick, so a
	// 600ms window expired before the answer existed and the call came back empty.
	rconFirstTimeout = 10 * time.Second

	// One command's answer can arrive as more than one packet -- each line printed
	// by rcon.print is its own -- so reads continue until the socket goes quiet.
	rconQuietWindow = 600 * time.Millisecond
)

type rconConn struct {
	host string
	port int
	pass string

	// One command at a time. The socket carries one response per command, so two callers
	// interleaving writes get each other's answers -- the game resets the connection, which
	// is the "housekeeping could not read research: EOF" that appeared once the cargo sweep
	// and housekeeping ran together.
	mu   sync.Mutex
	conn net.Conn
}

func (r *rconConn) close() {
	if r.conn != nil {
		_ = r.conn.Close()
		r.conn = nil
	}
}

// send runs one command, dialling and authenticating if that has not happened yet.
// A failed command is retried once on a fresh connection, because the usual cause
// is the game having restarted underneath a socket that was left open.
func (r *rconConn) send(command string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	out, err := r.attempt(command)
	if err == nil {
		return out, nil
	}

	r.close()
	// The game resets a socket it has just refused; a retry on the same tick hits the same
	// reset. Give it a moment, then try once more on a fresh connection.
	time.Sleep(200 * time.Millisecond)
	return r.attempt(command)
}

func (r *rconConn) attempt(command string) (string, error) {
	if r.conn == nil {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", r.host, r.port), rconDialTimeout)
		if err != nil {
			return "", err
		}

		if _, err := conn.Write(rconPacket(1, rconTypeAuth, r.pass)); err != nil {
			conn.Close()
			return "", err
		}

		id, _, _, err := rconRead(conn, rconReadTimeout)
		if err != nil {
			conn.Close()
			return "", err
		}
		if id == -1 {
			conn.Close()
			return "", fmt.Errorf("rcon: authentication failed")
		}

		r.conn = conn
	}

	if _, err := r.conn.Write(rconPacket(2, rconTypeCommand, command)); err != nil {
		return "", err
	}

	var parts []string
	first := true
	for {
		timeout := rconQuietWindow
		if first {
			timeout = rconFirstTimeout
		}
		_, kind, body, err := rconRead(r.conn, timeout)
		if err != nil {
			// Going quiet is how a response normally ends, so a timeout with
			// nothing read at all is an empty answer rather than a failure.
			if len(parts) == 0 {
				if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
					return "", nil
				}
				return "", err
			}
			break
		}
		first = false
		if kind == rconTypeResponse && strings.TrimSpace(body) != "" {
			parts = append(parts, strings.TrimSpace(body))
		}
	}

	// A JSON answer can be split across RCON packets; joining those with a newline inserts
	// one inside a string and makes the answer unparseable. Console output is genuinely
	// line-based, so only a JSON-looking answer is concatenated.
	joined := strings.Join(parts, "\n")
	if len(parts) > 0 {
		first := strings.TrimSpace(parts[0])
		if strings.HasPrefix(first, "{") || strings.HasPrefix(first, "[") {
			joined = strings.Join(parts, "")
		}
	}
	return joined, nil
}

func rconPacket(id, kind int32, body string) []byte {
	payload := append([]byte(body), 0x00, 0x00)

	packet := make([]byte, 12+len(payload))
	// length covers everything after the length field itself
	binary.LittleEndian.PutUint32(packet[0:], uint32(len(payload)+8))
	binary.LittleEndian.PutUint32(packet[4:], uint32(id))
	binary.LittleEndian.PutUint32(packet[8:], uint32(kind))
	copy(packet[12:], payload)

	return packet
}

func rconRead(conn net.Conn, timeout time.Duration) (id, kind int32, body string, err error) {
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
