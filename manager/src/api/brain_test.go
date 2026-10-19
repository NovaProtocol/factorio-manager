package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// A node answers 200 whatever its mod says, so the manager has to read the answer. Since the
// mod guards a topology change while anybody is connected, a 200 that says "skipped" is not
// an application -- and if it were remembered as one, a newly added server or a changed
// address would never reach a planet that always has somebody on it.
func TestPushTopologyRetriesASkippedAnswer(t *testing.T) {
	withStateDir(t)

	answer := `{"instance":"nauvis","skipped":"somebody is connected"}`
	calls := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/topology" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		calls++
		_ = json.NewEncoder(w).Encode(map[string]string{"output": answer})
	}))
	defer server.Close()

	previousRegistry, previousBoard, previousSeen := registry, board, topologySeen
	previousWasUp, previousBusy := wasUp, topologyBusy
	defer func() {
		registry, board, topologySeen = previousRegistry, previousBoard, previousSeen
		wasUp, topologyBusy = previousWasUp, previousBusy
	}()

	// One reachable server and one that is stopped, so the fleet expects one destination and
	// only the reachable server is pushed to.
	registry = nodes.NewRegistry([]nodes.Node{
		{ID: "nauvis", Name: "Nauvis", API: server.URL, Address: "nauvis:34197", Kind: "planet"},
		{ID: "gleba", Name: "Gleba", API: "http://127.0.0.1:1", Address: "gleba:34197", Kind: "planet"},
	})
	board = map[string]ServerState{"nauvis": {Reachable: true, Running: true}}
	topologySeen = map[string]string{}
	wasUp = map[string]bool{}
	topologyBusy = map[string]bool{}

	pushTopology()
	if calls != 1 {
		t.Fatalf("the first push made %d call(s), want 1", calls)
	}
	if topologySeen["nauvis"] != "" {
		t.Fatalf("a skipped push was remembered as applied: %q", topologySeen["nauvis"])
	}

	// Still busy: it has to be sent again rather than counted as done.
	pushTopology()
	if calls != 2 {
		t.Fatalf("a skipped push was not retried: %d call(s) in total, want 2", calls)
	}

	// Nobody is connected now. The mod applies it, and from then on the manager can stop
	// sending the same table.
	answer = `{"instance":"nauvis","destinations":1}`
	applied := board["nauvis"]
	applied.Destinations = 1
	board["nauvis"] = applied

	pushTopology()
	if calls != 3 {
		t.Fatalf("the answer that applied was not pushed: %d call(s), want 3", calls)
	}
	if topologySeen["nauvis"] == "" {
		t.Fatal("an applied push was not remembered")
	}

	pushTopology()
	if calls != 3 {
		t.Fatalf("an applied push was sent again: %d call(s), want 3", calls)
	}
}

func TestSkippedReason(t *testing.T) {
	for _, test := range []struct {
		name   string
		output string
		want   string
	}{
		{"busy", `{"instance":"nauvis","skipped":"somebody is connected"}`, "somebody is connected"},
		{"applied", `{"instance":"nauvis","destinations":2}`, ""},
		{"unchanged", `{"instance":"nauvis","destinations":2,"unchanged":true}`, ""},
		{"empty", "", ""},
		{"not json", "no answer", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := skippedReason(test.output); got != test.want {
				t.Fatalf("skippedReason(%q) = %q, want %q", test.output, got, test.want)
			}
		})
	}
}
