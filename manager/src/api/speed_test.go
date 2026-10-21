package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// The fleet's speeds are kept between restarts, and an archive's copy wins when that world is
// loaded: the numbers belong to the world, not to the session that set them.
func TestStoredSpeeds(t *testing.T) {
	withStateDir(t)

	if _, stored := storedSpeedOf("nauvis"); stored {
		t.Errorf("a speed was stored before anything was set")
	}

	if err := setStoredSpeed("nauvis", 5); err != nil {
		t.Fatalf("storing a speed failed: %v", err)
	}
	if speed, stored := storedSpeedOf("nauvis"); !stored || speed != 5 {
		t.Errorf("read back %v (stored %v), want 5", speed, stored)
	}

	if err := adoptStoredSpeeds(map[string]float64{"nauvis": 2, "vulcanus": 0.5}); err != nil {
		t.Fatalf("adopting an archive's speeds failed: %v", err)
	}
	if speed, _ := storedSpeedOf("nauvis"); speed != 2 {
		t.Errorf("the archive's speed did not win: got %v, want 2", speed)
	}

	// And only the servers an archive holds are written back into its metadata.
	forArchive := speedsFor(map[string]map[string]any{"nauvis": nil})
	if len(forArchive) != 1 || forArchive["nauvis"] != 2 {
		t.Errorf("speedsFor gave %v, want just nauvis at 2", forArchive)
	}
}

// A speed is a fact about a game the manager runs. An external instance's game is not one, so
// the call refuses rather than storing a number it could never apply.
func TestExternalSpeedIsRefused(t *testing.T) {
	withStateDir(t)

	previous := registry
	registry = nodes.NewRegistry([]nodes.Node{{
		ID: "bps", Name: "Blueprint Simulator", Kind: "custom",
		External: true, Address: "10.0.0.5:34197",
	}})
	t.Cleanup(func() { registry = previous })

	request := httptest.NewRequest(http.MethodPost, "/api/fleet/speed",
		strings.NewReader(`{"speeds":{"bps":5}}`))
	recorder := httptest.NewRecorder()

	FleetSpeedHandler(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("the call answered %d: %s", recorder.Code, recorder.Body.String())
	}

	var answer map[string]string
	if err := json.NewDecoder(recorder.Body).Decode(&answer); err != nil {
		t.Fatalf("the answer is unreadable: %v", err)
	}
	if answer["bps"] != "an external instance keeps its own speed" {
		t.Fatalf("the answer is %q", answer["bps"])
	}
	if _, stored := storedSpeedOf("bps"); stored {
		t.Error("a speed was stored for an external instance")
	}
}

// The range the manager will ask a server for, and the values refused rather than sent to a
// running game.
func TestValidateSpeed(t *testing.T) {
	cases := []struct {
		speed float64
		ok    bool
	}{
		{1, true},
		{2, true},
		{0.5, true},
		{100, true},

		// Zero is a world nobody can play, and a negative or absurd speed is not something
		// to hand to a running game.
		{0, false},
		{-1, false},
		{1000, false},
	}

	for _, c := range cases {
		err := validateSpeed(c.speed)
		if c.ok && err != nil {
			t.Errorf("speed %v was refused: %v", c.speed, err)
		}
		if !c.ok && err == nil {
			t.Errorf("speed %v was allowed", c.speed)
		}
	}
}
