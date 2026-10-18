package api

import "testing"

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

// The console line a speed becomes, and the values that are refused rather than sent to a
// running game.
func TestSpeedCommand(t *testing.T) {
	cases := []struct {
		speed float64
		want  string
		ok    bool
	}{
		{1, "game.speed = 1", true},
		{2, "game.speed = 2", true},
		{0.5, "game.speed = 0.5", true},
		{2.5, "game.speed = 2.5", true},
		{100, "game.speed = 100", true},

		// Zero is a world nobody can play, and a negative or absurd speed is not something
		// to hand to a running game.
		{0, "", false},
		{-1, "", false},
		{1000, "", false},
	}

	for _, c := range cases {
		got, err := speedCommand(c.speed)
		if c.ok && err != nil {
			t.Errorf("speed %v was refused: %v", c.speed, err)
		}
		if !c.ok && err == nil {
			t.Errorf("speed %v was allowed, giving %q", c.speed, got)
		}
		if got != c.want {
			t.Errorf("speed %v became %q, want %q", c.speed, got, c.want)
		}
	}
}
