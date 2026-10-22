package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// The game's output, kept in memory so the manager can follow it live.
//
// The container's own stdout is still where the text goes -- `docker logs` is how
// anyone reads a node without the manager -- and this ring is the second copy the
// Logs and Console pages subscribe to. One writer feeds both so they cannot drift.

type logRing struct {
	mu    sync.Mutex
	lines []string
	size  int
	subs  map[chan string]struct{}
}

func newLogRing(size int) *logRing {
	return &logRing{size: size, subs: map[chan string]struct{}{}}
}

func (l *logRing) add(line string) {
	l.mu.Lock()
	l.lines = append(l.lines, line)
	if overflow := len(l.lines) - l.size; overflow > 0 {
		l.lines = l.lines[overflow:]
	}
	subs := make([]chan string, 0, len(l.subs))
	for sub := range l.subs {
		subs = append(subs, sub)
	}
	l.mu.Unlock()

	for _, sub := range subs {
		// Dropped rather than blocking: a browser that has stopped reading must
		// not be able to stall the game's output pipe.
		select {
		case sub <- line:
		default:
		}
	}
}

func (l *logRing) tail(count int) []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	if count <= 0 || count > len(l.lines) {
		count = len(l.lines)
	}
	out := make([]string, count)
	copy(out, l.lines[len(l.lines)-count:])
	return out
}

func (l *logRing) subscribe() chan string {
	sub := make(chan string, 256)
	l.mu.Lock()
	l.subs[sub] = struct{}{}
	l.mu.Unlock()
	return sub
}

func (l *logRing) unsubscribe(sub chan string) {
	l.mu.Lock()
	delete(l.subs, sub)
	l.mu.Unlock()
}

// tee copies one of the game's output pipes to stdout and into the ring.
func (n *Node) tee(source io.Reader) {
	scanner := bufio.NewScanner(source)
	// The game writes long lines (dump-data, mod lists), and the default 64 KB
	// limit would end the scan mid-run.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		fmt.Fprintln(os.Stdout, line)
		n.log.add(line)
		n.applyOutbound(line)
	}
}

// logTail answers from the game's own factorio-current.log rather than the ring:
// the file survives a node restart and holds the whole run, which is what someone
// opening the Logs page expects to see. The ring stays what the live stream uses.
func (n *Node) logTail(count int) ([]string, error) {
	path := filepath.Join(n.dir, "factorio-current.log")

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	lines := make([]string, 0, count)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) > count {
			lines = lines[1:]
		}
	}
	if err := scanner.Err(); err != nil {
		return lines, err
	}

	return lines, nil
}

// streamLog is Server-Sent Events rather than a websocket.
//
// The manager already owns the browser's websocket and fans every node into it, so
// this direction only needs one-way push and SSE is that with less machinery.
func (n *Node) streamLog(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported on this connection", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	// The tail first, so a page that connects sees history instead of waiting for
	// the next line the game happens to print.
	for _, line := range n.log.tail(200) {
		writeSSE(w, line)
	}
	flusher.Flush()

	sub := n.log.subscribe()
	defer n.log.unsubscribe(sub)

	for {
		select {
		case line := <-sub:
			writeSSE(w, line)
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// writeSSE frames one line. A newline inside the payload would end the event early,
// so each internal line is written as its own data field.
func writeSSE(w io.Writer, line string) {
	if _, err := fmt.Fprintf(w, "data: %s\n\n", sanitiseSSE(line)); err != nil {
		log.Printf("stream write failed: %v", err)
	}
}

func sanitiseSSE(line string) string {
	out := make([]rune, 0, len(line))
	for _, r := range line {
		if r == '\n' || r == '\r' {
			r = ' '
		}
		out = append(out, r)
	}
	return string(out)
}
