package api

import (
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// The fleet's level for a technology is the highest any server reports.
//
// This is the whole point of the feature: a level is work a planet really produced, so the
// split world keeps the best of it instead of letting each save drift on its own. The live
// fleet had one planet at level 39 while the other five sat at 17.
func TestMergeLevelsKeepsTheHighestReading(t *testing.T) {
	merger := &researchMerger{levels: map[string]int{}}

	merger.mergeLevels(map[string]nodes.Research{
		"nauvis":   {Levels: map[string]int{"asteroid-productivity": 39, "plastic-bar-productivity": 12}},
		"vulcanus": {Levels: map[string]int{"asteroid-productivity": 17, "plastic-bar-productivity": 7}},
		"gleba":    {Levels: map[string]int{"asteroid-productivity": 17}},
	})

	if got := merger.levels["asteroid-productivity"]; got != 39 {
		t.Errorf("asteroid-productivity: got %d, want 39 (the highest reading)", got)
	}
	if got := merger.levels["plastic-bar-productivity"]; got != 12 {
		t.Errorf("plastic-bar-productivity: got %d, want 12 (the highest reading)", got)
	}
}

// A level the games no longer agree on must not linger: the map is recomputed every poll,
// like the completed set. A technology nobody reports any more disappears from the fleet's
// view rather than being served as current forever.
func TestMergeLevelsDoesNotAccumulate(t *testing.T) {
	merger := &researchMerger{levels: map[string]int{}}

	merger.mergeLevels(map[string]nodes.Research{
		"nauvis": {Levels: map[string]int{"worker-robots-speed-7": 19}},
	})
	merger.mergeLevels(map[string]nodes.Research{
		"nauvis": {Levels: map[string]int{"worker-robots-speed-7": 2}},
	})

	if got := merger.levels["worker-robots-speed-7"]; got != 2 {
		t.Errorf("got %d, want the current reading 2, not the previous maximum", got)
	}
}

// A server that reports no levels at all contributes nothing rather than a zero, which
// would otherwise look like a planet that reset its levels.
func TestMergeLevelsIgnoresServersWithoutLevels(t *testing.T) {
	merger := &researchMerger{levels: map[string]int{}}

	merger.mergeLevels(map[string]nodes.Research{
		"nauvis":   {Levels: map[string]int{"health": 4}},
		"vulcanus": {Levels: nil},
	})

	if got := merger.levels["health"]; got != 4 {
		t.Errorf("got %d, want 4: an empty reading is not a zero", got)
	}
	if len(merger.levels) != 1 {
		t.Errorf("kept %d technologies, want 1", len(merger.levels))
	}
}

// The view has to carry the levels, otherwise the manager knows them and nobody can see
// them -- the same trap as a capability with no affordance.
func TestResearchViewCarriesLevels(t *testing.T) {
	merger := &researchMerger{
		levels: map[string]int{"asteroid-productivity": 39},
		last:   map[string]nodes.Research{},
		done:   map[string]bool{},
	}

	view := merger.view()
	if got := view.Levels["asteroid-productivity"]; got != 39 {
		t.Errorf("view levels: got %d, want 39", got)
	}
}

// whatTargetsWouldBeRaised is the selection pushLevels performs, with the registry kept out
// of it: which technologies a reading should be told, and which are left alone.
func whatTargetsWouldBeRaised(fleet map[string]int, reading nodes.Research) map[string]int {
	wanted := map[string]int{}
	for name, level := range fleet {
		if level <= readingLevel(reading, name) {
			continue
		}
		if !readingReady(reading, name) {
			continue
		}
		wanted[name] = level
	}
	return wanted
}

// Only raise, and only what the server can take.
//
// A level write enables a technology, so a server that never unlocked one is skipped rather
// than forced open; and a server already at or above the fleet's level is left alone,
// because writing the fleet value over it would undo work it had already done.
func TestLevelPushOnlyRaisesReadyTechnologies(t *testing.T) {
	fleet := map[string]int{"asteroid-productivity": 39, "health": 5}

	behind := nodes.Research{Levels: map[string]int{"asteroid-productivity": 17, "health": 3}}
	wanted := whatTargetsWouldBeRaised(fleet, behind)
	if wanted["asteroid-productivity"] != 39 {
		t.Errorf("a server behind the bar takes the fleet level, got %d", wanted["asteroid-productivity"])
	}
	if wanted["health"] != 5 {
		t.Errorf("health: got %d, want 5", wanted["health"])
	}

	ahead := nodes.Research{Levels: map[string]int{"asteroid-productivity": 41}}
	if wanted := whatTargetsWouldBeRaised(fleet, ahead); len(wanted) != 0 {
		t.Errorf("a server ahead of the fleet must not be lowered, got %v", wanted)
	}

	level := nodes.Research{Levels: map[string]int{"asteroid-productivity": 39}}
	if wanted := whatTargetsWouldBeRaised(fleet, level); len(wanted) != 0 {
		t.Errorf("a server already at the fleet level is not written again, got %v", wanted)
	}

	// No levels reported: the server is not ready for any of them, and a write would force
	// the technology open.
	locked := nodes.Research{Levels: map[string]int{}}
	if wanted := whatTargetsWouldBeRaised(fleet, locked); len(wanted) != 0 {
		t.Errorf("a locked server must not be written, got %v", wanted)
	}

	// The mod's own readiness answer is authoritative: a technology it reports as locked is
	// skipped even though it comes with a level, which is what stops a refused write being
	// re-sent on every poll.
	reported := nodes.Research{
		Levels: map[string]int{"asteroid-productivity": 17, "health": 1},
		Ready:  map[string]bool{"asteroid-productivity": true, "health": false},
	}
	mixed := whatTargetsWouldBeRaised(fleet, reported)
	if mixed["asteroid-productivity"] != 39 {
		t.Errorf("a ready technology behind the bar takes the fleet level, got %d", mixed["asteroid-productivity"])
	}
	if _, ok := mixed["health"]; ok {
		t.Error("a technology the mod reports as locked must not be written")
	}
}

// Readiness comes from the mod's report, and only falls back to "a level was reported" when
// an older reading carried no readiness at all.
func TestReadingReadyPrefersTheModAnswer(t *testing.T) {
	if readingReady(nodes.Research{Levels: nil, Ready: nil}, "health") {
		t.Error("no reading at all is not ready")
	}
	if readingReady(nodes.Research{Levels: map[string]int{}, Ready: nil}, "health") {
		t.Error("a technology the server did not report is not ready")
	}
	if !readingReady(nodes.Research{Levels: map[string]int{"health": 1}, Ready: nil}, "health") {
		t.Error("a technology the server reported is ready")
	}

	locked := nodes.Research{
		Levels: map[string]int{"artillery-shell-range-1": 1},
		Ready:  map[string]bool{"artillery-shell-range-1": false},
	}
	if readingReady(locked, "artillery-shell-range-1") {
		t.Error("the mod said the technology is locked, so it must not be written")
	}

	unlocked := nodes.Research{
		Levels: map[string]int{"artillery-shell-range-1": 1},
		Ready:  map[string]bool{"artillery-shell-range-1": true},
	}
	if !readingReady(unlocked, "artillery-shell-range-1") {
		t.Error("the mod said the technology can take a write")
	}
}
