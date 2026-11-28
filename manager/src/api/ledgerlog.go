package api

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// The ledger's own log.
//
// Every correction the ledger makes belongs on one page an operator can read: a hub that
// disagreed with it, what it was told to hold, and what it did about it. That is a different
// kind of line from the manager's own log -- it is a running account of the ledger's authority
// over the fleet, not a diagnostic -- so it is kept in its own ring and served on its own
// route. The route reads no node, so the page opens with the fleet down and while another
// profile is active.
type ledgerLogRing struct {
	mu    sync.Mutex
	lines []string
	max   int
}

const ledgerLogMax = 2000

var ledgerLog = &ledgerLogRing{max: ledgerLogMax}

// ledgerLogf appends one line, timestamped. The ring is bounded: a ledger that is correcting
// a hub every second must not grow without limit.
func ledgerLogf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}

	ledgerLog.mu.Lock()
	defer ledgerLog.mu.Unlock()

	ledgerLog.lines = append(ledgerLog.lines,
		time.Now().UTC().Format("2006-01-02 15:04:05")+"  "+line)
	if overflow := len(ledgerLog.lines) - ledgerLog.max; overflow > 0 {
		ledgerLog.lines = ledgerLog.lines[overflow:]
	}
}

// LedgerLogLines returns the newest lines, oldest first, so the page reads top-down like a log.
func LedgerLogLines(count int) []string {
	ledgerLog.mu.Lock()
	defer ledgerLog.mu.Unlock()

	if count <= 0 || count > len(ledgerLog.lines) {
		count = len(ledgerLog.lines)
	}
	out := make([]string, count)
	copy(out, ledgerLog.lines[len(ledgerLog.lines)-count:])
	return out
}

// ledgerLogWarn is the shape every ledger warning takes, so the page is scannable:
//
//	WARNING: Nauvis planet side connector reported 100 spidertron, ledger stores 10. Action: set count to 10.
func ledgerLogWarn(where, reported string, stored string, action string) {
	ledgerLogf("WARNING: %s reported %s, ledger stores %s. Action: %s.", where, reported, stored, action)
}
