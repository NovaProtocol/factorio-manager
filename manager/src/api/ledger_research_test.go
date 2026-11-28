package api

import (
	"os"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// newLedgerProfile gives the test a profile with its own database.
func newLedgerProfile(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	profile.SetRoot(root)
	paths := profile.PathsFor("test")
	for _, dir := range []string{paths.Dir, paths.MetaDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	setCurrentProfile(paths)
	ledgerReset()
	researchForget()

	t.Cleanup(func() {
		setCurrentProfile(profile.Paths{})
		ledgerReset()
		researchForget()
	})
}

// researchLevelOf is the fleet's level for one technology, or 0 when the ledger has none.
func researchLevelOf(t *testing.T, technology string) int {
	t.Helper()
	levels, _ := ledgerResearchRows()
	for _, entry := range levels {
		if entry.Technology == technology {
			return entry.Level
		}
	}
	return 0
}

// A planet ahead of the fleet sets the fleet's level: the value is work it really produced,
// so it cannot be taken away by the others being behind.
func TestLedgerResearchTakesTheHigherLevel(t *testing.T) {
	newLedgerProfile(t)

	// raiseResearchOnPlanets needs a registry, and there is none in a unit test. What
	// matters here is the ledger's own answer, which is what every planet is compared to.
	ledgerApplyResearchLevel("nauvis", "asteroid-productivity", 39, true)
	if got := researchLevelOf(t, "asteroid-productivity"); got != 39 {
		t.Fatalf("level=%d, want 39", got)
	}

	// A lower report from another planet does not lower the fleet: it is a datagram that
	// was missed, and the planet is what gets corrected.
	ledgerApplyResearchLevel("vulcanus", "asteroid-productivity", 17, true)
	if got := researchLevelOf(t, "asteroid-productivity"); got != 39 {
		t.Fatalf("a lower report must not lower the fleet, level=%d, want 39", got)
	}
}

// The levels are the ledger's, so they survive the manager forgetting them and are read back
// from the database rather than recomputed from the servers.
func TestLedgerResearchSurvivesACacheDrop(t *testing.T) {
	newLedgerProfile(t)

	ledgerApplyResearchLevel("nauvis", "worker-robots-speed-7", 19, true)
	researchForget()

	if got := researchLevelOf(t, "worker-robots-speed-7"); got != 19 {
		t.Fatalf("level=%d after reopening the database, want 19", got)
	}
}

// What each planet is researching is recorded for the page and kept apart from the fleet's
// levels: it is never a value another planet is written.
func TestLedgerResearchRecordsEachPlanetsCurrent(t *testing.T) {
	newLedgerProfile(t)

	ledgerNoteResearchCurrent("nauvis", "asteroid-productivity")
	ledgerNoteResearchCurrent("vulcanus", "worker-robots-speed-7")

	_, planets := ledgerResearchRows()
	seen := map[string]string{}
	for _, entry := range planets {
		seen[entry.Planet] = entry.Current
	}
	if seen["nauvis"] != "asteroid-productivity" {
		t.Errorf("nauvis current=%q", seen["nauvis"])
	}
	if seen["vulcanus"] != "worker-robots-speed-7" {
		t.Errorf("vulcanus current=%q", seen["vulcanus"])
	}
}

// Research is additive: a ledger that predates these tables gains them without losing the
// cargo it already holds, and the schema stays the same so an older archive still loads.
func TestLedgerResearchTablesAreAdditive(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerApplyState(connectorState{
		Planet:   "nauvis",
		Role:     "planet",
		Exists:   true,
		Hub:      true,
		HasCargo: true,
		Cargo:    platformItemList{{Item: "stone", Quality: "normal", Count: 10}},
	}); err != nil {
		t.Fatal(err)
	}

	// Dropping the tables the research work added, as an older database would not have them.
	db, err := ledgerOpen()
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`DROP TABLE IF EXISTS ledger_research`,
		`DROP TABLE IF EXISTS ledger_research_planets`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	// A migration runs when the database is opened, so the next open has to be a real one:
	// the connection is memoized for the life of the process, which is the same thing the
	// manager does on the first request after a deploy.
	ledgerReset()
	researchForget()

	// The next open migrates them back, and the cargo the ledger already had is untouched.
	ledgerApplyResearchLevel("nauvis", "asteroid-productivity", 5, true)
	if got := researchLevelOf(t, "asteroid-productivity"); got != 5 {
		t.Fatalf("level=%d after re-migrating, want 5", got)
	}
	count, ok := ledgerItemCount("nauvis", "planet", "stone", "normal")
	if !ok || count != 10 {
		t.Fatalf("cargo count=%d ok=%v, want 10: the research tables must be additive", count, ok)
	}
}

// A report with no planet, no technology or no level is not a value the fleet can adopt.
func TestLedgerResearchIgnoresEmptyReports(t *testing.T) {
	newLedgerProfile(t)

	ledgerApplyResearchLevel("", "asteroid-productivity", 39, true)
	ledgerApplyResearchLevel("nauvis", "", 39, true)
	ledgerApplyResearchLevel("nauvis", "asteroid-productivity", 0, true)

	levels, planets := ledgerResearchRows()
	if len(levels) != 0 {
		t.Errorf("kept %v, want nothing", levels)
	}
	if len(planets) != 0 {
		t.Errorf("kept %v, want nothing", planets)
	}
}
