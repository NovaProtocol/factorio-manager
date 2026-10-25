package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

func TestPlatformLaunchRequestTargetsNauvis(t *testing.T) {
	freshPlatformStore()

	calls := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/platforms" {
			_ = json.NewEncoder(w).Encode(map[string]any{"platforms": []any{}})
			return
		}
		if r.URL.Path != "/call" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("could not decode call: %v", err)
			return
		}
		calls <- body
		_ = json.NewEncoder(w).Encode(map[string]any{"output": `{"ok":true}`})
	}))
	defer server.Close()

	previous := registry
	registry = nodes.NewRegistry([]nodes.Node{{ID: "nauvis", API: server.URL, Kind: "planet"}})
	t.Cleanup(func() { registry = previous })

	raw, _ := json.Marshal(map[string]any{
		"kind": "platform_launch_request", "instance": "vulcanus",
		"surface": "vulcanus", "origin_epoch": "launch-test", "seq": 1,
	})
	handlePlatformUDP(raw)

	select {
	case body := <-calls:
		if body["fn"] != "queue_launch_request" {
			t.Fatalf("expected queue_launch_request, got %#v", body["fn"])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no launch request call was made")
	}
}
