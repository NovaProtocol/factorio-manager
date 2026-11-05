package api

import (
	"io"
	"log"
	"os"
	"strings"
	"sync"
)

// The manager's own log is a source beside the game logs. It is captured in memory so the
// interface can tail it without knowing where the process's stdout went.
type managerLogRing struct {
	mu    sync.Mutex
	lines []string
	max   int
}

var managerLog = &managerLogRing{max: 500}

func (r *managerLogRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if line == "" {
			continue
		}
		r.lines = append(r.lines, line)
	}
	if overflow := len(r.lines) - r.max; overflow > 0 {
		r.lines = r.lines[overflow:]
	}
	return len(p), nil
}

// InstallManagerLog tees the standard logger into the ring as well as stderr.
func InstallManagerLog() {
	log.SetOutput(io.MultiWriter(os.Stderr, managerLog))
}

// ManagerLogLines returns the newest lines.
func ManagerLogLines(count int) []string {
	managerLog.mu.Lock()
	defer managerLog.mu.Unlock()

	if count <= 0 || count > len(managerLog.lines) {
		count = len(managerLog.lines)
	}
	out := make([]string, count)
	copy(out, managerLog.lines[len(managerLog.lines)-count:])
	return out
}
