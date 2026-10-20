package api

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// A stopped server is not a fault. The watchdog used to treat any node that was not running as
// dead, which killed the fleet whenever somebody deliberately stopped one server -- and would
// have killed it every time an external instance was added. Only a server the manager meant to
// be running may be reported dead.
func TestWatchdogOnlyActsOnServersExpectedToRun(t *testing.T) {
	var kills int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/kill" {
			atomic.AddInt32(&kills, 1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	previousRegistry, previousBoard := registry, board
	previousExpected := expected
	defer func() {
		registry, board, expected = previousRegistry, previousBoard, previousExpected
		watchMu.Lock()
		watchHold, quietStreak, deadStreak, busyUntil = "", 0, 0, time.Time{}
		watchMu.Unlock()
	}()

	registry = nodes.NewRegistry([]nodes.Node{
		{ID: "nauvis", API: server.URL},
		{ID: "gleba", API: server.URL},
		{ID: "fulgora", API: server.URL},
	})

	// Two stopped on purpose, one running. The fleet is whole.
	board = map[string]ServerState{
		"nauvis":  {Reachable: true, Running: false},
		"gleba":   {Reachable: true, Running: false},
		"fulgora": {Reachable: true, Running: true},
	}
	states := map[string]ServerState{
		"nauvis":  board["nauvis"],
		"gleba":   board["gleba"],
		"fulgora": board["fulgora"],
	}

	expected = map[string]string{"nauvis": "stopped", "gleba": "stopped", "fulgora": "running"}
	watchMu.Lock()
	watchHold, quietStreak, deadStreak, busyUntil = "", 0, 0, time.Time{}
	watchMu.Unlock()

	for i := 0; i < watchdogPolls+1; i++ {
		watchdog(states)
	}
	if got := atomic.LoadInt32(&kills); got != 0 {
		t.Fatalf("a stopped-but-expected fleet triggered %d kill(s)", got)
	}

	// Now nauvis was meant to be running and is not: after the streak the fleet is killed.
	expected["nauvis"] = "running"
	for i := 0; i < watchdogPolls; i++ {
		watchdog(states)
	}
	if got := atomic.LoadInt32(&kills); got == 0 {
		t.Fatal("a server expected to run that stopped did not trigger a kill")
	}
}
