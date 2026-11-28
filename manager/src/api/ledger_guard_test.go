package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

func climbingFor(t *testing.T, planet, side, item string, from, to int64) {
	t.Helper()
	key := readingKey(planet, side, item, "normal")

	// A baseline reading, then the same item seen climbing over the window. The window start is
	// back-dated so the elapsed time is real, and the last reading is one step BELOW the value
	// the test will hand the judge -- so the judge's own sighting is the growth it acts on.
	climbing(planet, side, item, "normal", from, ledgerGrowthWindow)
	readingsMu.Lock()
	readings[key] = reading{count: to - 1, at: time.Now(), since: time.Now().Add(-ledgerGrowthWindow), base: from}
	readingsMu.Unlock()
	if !climbing(planet, side, item, "normal", to, ledgerGrowthWindow) {
		t.Fatalf("%s did not register as climbing", item)
	}
	// Leave the store as the judge will find it: climbed, and due one more reading.
	readingsMu.Lock()
	readings[key] = reading{count: to - 1, at: time.Now(), since: time.Now().Add(-ledgerGrowthWindow), base: from}
	readingsMu.Unlock()
}

// setRequestRow writes one request row, which is the limit a hub is measured against. The
// manager has no request writer of its own -- requests arrive from the mod -- so a test that
// needs a limit writes the row itself rather than growing the API for it.
func setRequestRow(t *testing.T, planet, side, item, quality string, max int64) {
	t.Helper()
	db, err := ledgerOpen()
	if err != nil {
		t.Fatal(err)
	}
	if err := ledgerEnsurePlanet(db, planet); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(`INSERT INTO %s
		(side,section,item,quality,count,max_count,request_from,import_from,
		 minimum_delivery_count,revision,event_id,updated_at)
		VALUES(?,?,?,?,?,?,NULL,NULL,NULL,0,'',?)
		ON CONFLICT(side,section,item,quality) DO UPDATE SET max_count=excluded.max_count`,
		ledgerTable(planet, "requests")),
		side, "incoming", item, ledgerQuality(quality), max, max, "test"); err != nil {
		t.Fatal(err)
	}
}

// The ledger is the authority once it exists: a hub that disagrees is corrected to it.
func TestJudgeCorrectsAHubToTheLedger(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("nauvis", "planet", "spidertron", "normal", 10, "state"); err != nil {
		t.Fatal(err)
	}
	known, recorded := ledgerCargoRow("nauvis", "planet", "spidertron", "normal")
	if !recorded || known != 10 {
		t.Fatalf("ledger row = %d recorded=%v, want 10 true", known, recorded)
	}

	// A modest disagreement is corrected to the ledger.
	verdict := judgeLedgerItem("nauvis", "planet", "spidertron", "normal", 12, known, recorded)
	if !verdict.Correct || verdict.Shutdown {
		t.Fatalf("verdict = %+v, want a correction", verdict)
	}
	if verdict.Count != 10 {
		t.Errorf("corrected to %d, want the ledger's 10", verdict.Count)
	}

	// 100 against 10 with no request row is corrected, not stopped: the runaway guard needs a
	// request to be a multiple of, and this item was never requested. Without a request the
	// ledger's own count is a poor proxy -- a row of 100 against 100,000 would read as 1000x.
	unrequested := judgeLedgerItem("nauvis", "planet", "spidertron", "normal", 100, known, recorded)
	if unrequested.Shutdown {
		t.Fatalf("verdict = %+v: with no request there is nothing to be a multiple of", unrequested)
	}
	if !unrequested.Correct {
		t.Error("it is still corrected to the ledger")
	}

	// The same disagreement on an item with a request IS a shutdown.
	setRequestRow(t, "nauvis", "planet", "spidertron", "normal", 10)
	climbingFor(t, "nauvis", "planet", "spidertron", 10, 100)
	runaway := judgeLedgerItem("nauvis", "planet", "spidertron", "normal", 100, known, recorded)
	if !runaway.Shutdown {
		t.Fatalf("verdict = %+v, want a shutdown for 10x over a request of 10", runaway)
	}
}

// A row the ledger has never recorded has no authority: writing 0 for it is how a full hub was
// emptied on a fleet start.
func TestJudgeLeavesAMissingRowAlone(t *testing.T) {
	newLedgerProfile(t)

	known, recorded := ledgerCargoRow("nauvis", "planet", "agricultural-science-pack", "normal")
	if recorded {
		t.Fatal("the row should not exist in a fresh ledger")
	}
	verdict := judgeLedgerItem("nauvis", "planet", "agricultural-science-pack", "normal", 2000, known, recorded)
	if verdict.Correct || verdict.Shutdown {
		t.Fatalf("verdict = %+v, want no action for an item the ledger never recorded", verdict)
	}
}

// Agreement is the steady state and must not log or write.
func TestJudgeAgrees(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("nauvis", "planet", "stone", "normal", 60000, "state"); err != nil {
		t.Fatal(err)
	}
	known, recorded := ledgerCargoRow("nauvis", "planet", "stone", "normal")
	verdict := judgeLedgerItem("nauvis", "planet", "stone", "normal", 60000, known, recorded)
	if verdict.Correct || verdict.Shutdown {
		t.Errorf("verdict = %+v, want agreement", verdict)
	}
}

// A hub multiples over its request count is a bug, not cargo: it stops the instance instead of
// writing the ledger's value over it.
func TestJudgeStopsARunaway(t *testing.T) {
	newLedgerProfile(t)

	// The operator's own example: a hub reporting 110,342 space science pack against a
	// request of 10,338 is 10.67x over, and is not cargo.
	if err := ledgerSetItem("nauvis", "planet", "space-science-pack", "normal", 10338, "state"); err != nil {
		t.Fatal(err)
	}
	setRequestRow(t, "nauvis", "planet", "space-science-pack", "normal", 10338)
	climbingFor(t, "nauvis", "planet", "space-science-pack", 10338, 110342)
	known, recorded := ledgerCargoRow("nauvis", "planet", "space-science-pack", "normal")

	verdict := judgeLedgerItem("nauvis", "planet", "space-science-pack", "normal", 110342, known, recorded)
	if !verdict.Shutdown {
		t.Fatalf("verdict = %+v, want a shutdown for 10.67x over the request", verdict)
	}
	if !strings.Contains(verdict.Reason, "10.67x") {
		t.Errorf("reason = %q, want it to name the multiple", verdict.Reason)
	}
	if !strings.Contains(verdict.Reason, "100,004") {
		t.Errorf("reason = %q, want it to name the excess", verdict.Reason)
	}
	if verdict.Correct {
		t.Error("a runaway must not also be written as a correction")
	}
}

// Normal in-flight surplus is over the request and must NOT shut anything down: the guard is
// against a runaway, not against cargo in transit.
func TestJudgeToleratesNormalSurplus(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("nauvis", "planet", "calcite", "normal", 80500, "state"); err != nil {
		t.Fatal(err)
	}
	setRequestRow(t, "nauvis", "planet", "calcite", "normal", 80500)
	known, recorded := ledgerCargoRow("nauvis", "planet", "calcite", "normal")

	verdict := judgeLedgerItem("nauvis", "planet", "calcite", "normal", 82996, known, recorded)
	if verdict.Shutdown {
		t.Fatalf("verdict = %+v, want a correction for a 1.03x surplus", verdict)
	}
	if !verdict.Correct {
		t.Error("a surplus above the ledger's count is still corrected to the ledger")
	}
}

// The ledger is built from the side that has the least of each item, because that is the side
// that has shipped some away rather than the one holding a drifted surplus.
func TestBuildTakesTheLeastSide(t *testing.T) {
	newLedgerProfile(t)

	ledgerBuildCargoFromLeast("nauvis",
		platformItemList{
			{Item: "space-science-pack", Quality: "normal", Count: 50000},
			{Item: "calcite", Quality: "normal", Count: 90000},
		},
		platformItemList{
			{Item: "space-science-pack", Quality: "normal", Count: 470924},
			{Item: "calcite", Quality: "normal", Count: 78000},
		})

	if got, ok := ledgerCargoRow("nauvis", "planet", "space-science-pack", "normal"); !ok || got != 50000 {
		t.Errorf("space-science-pack = %d, want the least 50000", got)
	}
	if got, ok := ledgerCargoRow("nauvis", "planet", "calcite", "normal"); !ok || got != 78000 {
		t.Errorf("calcite = %d, want the least 78000", got)
	}
}

// An item present on only one side is still built from that side: the other never recorded it.
func TestBuildUsesTheOnlySideThatHasIt(t *testing.T) {
	newLedgerProfile(t)

	ledgerBuildCargoFromLeast("aquilo",
		platformItemList{},
		platformItemList{{Item: "metallurgic-science-pack", Quality: "normal", Count: 95082}})

	if got, ok := ledgerCargoRow("aquilo", "planet", "metallurgic-science-pack", "normal"); !ok || got != 95082 {
		t.Errorf("= %d, want 95082 from the only side that reported it", got)
	}
}

// A zero on the ledger side must not empty a hub.
//
// Measured on the live fleet: pod deltas drove `agricultural-science-pack` to 0 in the ledger
// while the hub held 2,000, and the apply then deleted all 2,000. A sync whose purpose is to
// keep the sides equal never resolves that by deleting the inventory.
func TestJudgeNeverEmptiesAHub(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("nauvis", "planet", "agricultural-science-pack", "normal", 0, "pod"); err != nil {
		t.Fatal(err)
	}
	known, recorded := ledgerCargoRow("nauvis", "planet", "agricultural-science-pack", "normal")
	if !recorded {
		t.Fatal("the zero row exists and is recorded")
	}

	verdict := judgeLedgerItem("nauvis", "planet", "agricultural-science-pack", "normal", 2000, known, recorded)
	if verdict.Correct {
		t.Fatalf("verdict = %+v: a lost ledger row must not be enforced over a full hub", verdict)
	}
	if verdict.Shutdown {
		t.Errorf("verdict = %+v: a lost row is not a runaway", verdict)
	}
	if verdict.Reason == "" {
		t.Error("it still has to be reported, or the row is lost silently")
	}
}

// The probe has to record the side it probed, or the two rows drift apart for good.
//
// Measured on the live fleet: the probe corrected the hub but wrote nothing to the ledger, so
// the space row kept its own history -- 7 items differed on nauvis, 5 on aquilo, permanently.
func TestProbeRecordsItsOwnSide(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("nauvis", "planet", "space-science-pack", "normal", 48020, "state"); err != nil {
		t.Fatal(err)
	}
	if err := ledgerSetItem("nauvis", "space", "space-science-pack", "normal", 39519, "state"); err != nil {
		t.Fatal(err)
	}

	// A space probe reports what its hub holds; the guard decides and the row it came from
	// takes the ledger's count.
	known, recorded := ledgerCargoRow("nauvis", "planet", "space-science-pack", "normal")
	verdict := judgeLedgerItem("nauvis", "space", "space-science-pack", "normal", 39519, known, recorded)
	if !verdict.Correct || verdict.Count != 48020 {
		t.Fatalf("verdict = %+v, want a correction to 48020", verdict)
	}
	ledgerRecordCargoItem("space", "nauvis", "space-science-pack", "normal", verdict.Count)

	p, _ := ledgerCargoRow("nauvis", "planet", "space-science-pack", "normal")
	s, _ := ledgerCargoRow("nauvis", "space", "space-science-pack", "normal")
	if p != s {
		t.Errorf("rows still differ: planet=%d space=%d", p, s)
	}
	if s != 48020 {
		t.Errorf("space row = %d, want the ledger's 48020", s)
	}
}

// A hung stop is a fault: a stop that left games running blocks the save schedule for ever.
// A stop that actually stopped, and a world nobody has an opinion about, are not.
//
// This is the shape that wedged the live fleet: five games still up under `expected=stopped`
// while the manager reported "stopping" for eighteen minutes.
func TestHungStopIsAFault(t *testing.T) {
	newLedgerProfile(t)

	cases := []struct {
		expected string
		running  bool
		want     bool
	}{
		{"stopped", true, true},   // the stop never finished
		{"stopped", false, false}, // a stop that worked
		{"running", true, false},  // healthy
		{"", true, false},         // nobody has formed an opinion
	}
	for _, c := range cases {
		setExpected("nauvis", c.expected)
		state := ServerState{Node: nodes.Node{ID: "nauvis", Kind: "planet"},
			Reachable: true, Running: c.running, Expected: c.expected}
		if got := hungStop("nauvis", state); got != c.want {
			t.Errorf("expected=%q running=%v: hung=%v, want %v", c.expected, c.running, got, c.want)
		}
	}
}

// A probe is judged against its own side's row, not the planet's.
//
// The two sides hold different amounts by design -- one has shipped some away and the other has
// not -- so judging a space reading against the planet row and writing that number into the
// space row makes the space row permanently wrong. Measured: the space-side vulcanus hub held
// 31,004 calcite against a space row of 45,880, which was the planet's count copied there.
func TestProbeJudgesItsOwnSide(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("vulcanus", "planet", "calcite", "normal", 45880, "state"); err != nil {
		t.Fatal(err)
	}
	if err := ledgerSetItem("vulcanus", "space", "calcite", "normal", 31004, "state"); err != nil {
		t.Fatal(err)
	}

	known, recorded := ledgerCargoRow("vulcanus", "space", "calcite", "normal")
	if known != 31004 {
		t.Fatalf("space row = %d, want its own 31004 and not the planet's 45880", known)
	}
	// The space hub reports 31,004, which is its own row: agreement, nothing to write.
	v := judgeLedgerItem("vulcanus", "space", "calcite", "normal", 31004, known, recorded)
	if v.Correct || v.Shutdown {
		t.Errorf("verdict = %+v: the hub matches its own row, so there is nothing to do", v)
	}
}

// A stored over-supply must never stop an instance.
//
// Measured on the live fleet: the save itself holds biter-egg at 500 against a request of 100,
// flat on both hubs and both rows for minutes. The guard stopped the instance for it, the
// watchdog killed the fleet without saving, and it fired again on the next start -- because
// restarting cannot change what the save contains. No threshold fixes that: a bigger number just
// means it takes longer to reach.
func TestStoredOversupplyNeverShutsDown(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "biter-egg", "normal", 500, "state")
	setRequestRow(t, "nauvis", "planet", "biter-egg", "normal", 100)

	// Five readings, identical, as a settled world reports it.
	for i := 0; i < 5; i++ {
		v := judged(t, "nauvis", "planet", "biter-egg", 500)
		if v.Shutdown {
			t.Fatalf("verdict = %+v: a count the save was taken with is not a bug", v)
		}
	}

	// It is still corrected to the ledger -- it is only the shutdown that is refused.
	v := judged(t, "nauvis", "planet", "biter-egg", 900)
	if v.Shutdown {
		t.Fatalf("verdict = %+v: one report over the request is not growth", v)
	}
}
