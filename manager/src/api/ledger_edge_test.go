package api

import (
	"strings"
	"testing"
)

// This file walks the ledger guard's decisions one edge case at a time. Every case here is a
// shape that was seen on the live fleet or that would lose items if it were answered wrong, so
// each one is pinned rather than left to reasoning.

// newLedgerRow writes a cargo row, so a test can set up exactly one reading.
func newLedgerRow(t *testing.T, planet, side, item, quality string, count int64, source string) {
	t.Helper()
	if err := ledgerSetItem(planet, side, item, quality, count, source); err != nil {
		t.Fatal(err)
	}
}

// climbingFor makes an item genuinely climbing: several readings, each higher, spanning the
// growth window. Anything shorter is a single reading, which is what the guard now refuses to
// act on -- a save can be taken with an item already over its request.

// judged runs the guard as a caller would: against the planet row, for a probe on `side`.
func judged(t *testing.T, planet, side, item string, reported int64) ledgerGuardVerdict {
	t.Helper()
	known, recorded := ledgerCargoRow(planet, "planet", item, "normal")
	return judgeLedgerItem(planet, side, item, "normal", reported, known, recorded)
}

// --- the two directions a hub can disagree -----------------------------------------------

// A hub holding fewer than the ledger is the ordinary correction: raise it.
func TestEdgeHubBelowLedger(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "steel-plate", "normal", 3000, "state")

	v := judged(t, "nauvis", "planet", "steel-plate", 1200)
	if !v.Correct || v.Count != 3000 || v.Shutdown {
		t.Fatalf("verdict = %+v, want a raise to 3000", v)
	}
}

// A hub holding more than the ledger is lowered to it: the ledger is the authority once it
// exists, so a surplus is not kept.
func TestEdgeHubAboveLedger(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "steel-plate", "normal", 3000, "state")

	v := judged(t, "nauvis", "planet", "steel-plate", 3192)
	if !v.Correct || v.Count != 3000 {
		t.Fatalf("verdict = %+v, want a lower to 3000", v)
	}
	if v.Shutdown {
		t.Error("a 1.06x surplus is not a runaway")
	}
}

// Equal is the steady state: no write, no log, no shutdown. This is the case that runs most
// often, so it has to be silent.
func TestEdgeAgreementIsSilent(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "steel-plate", "normal", 3000, "state")

	v := judged(t, "nauvis", "planet", "steel-plate", 3000)
	if v.Correct || v.Shutdown || v.Reason != "" {
		t.Fatalf("verdict = %+v, want complete silence", v)
	}
}

// --- the rows that must never be enforced -----------------------------------------------

// The ledger has never recorded the item: the hub is the only thing that knows, and writing 0
// would empty it. This was the bug that cleared a full hub on every fleet start.
func TestEdgeMissingRowIsNeverWritten(t *testing.T) {
	newLedgerProfile(t)

	known, recorded := ledgerCargoRow("nauvis", "planet", "metallurgic-science-pack", "normal")
	if recorded {
		t.Fatal("the row should not exist")
	}
	v := judgeLedgerItem("nauvis", "space", "metallurgic-science-pack", "normal", 95082, known, recorded)
	if v.Correct || v.Shutdown {
		t.Fatalf("verdict = %+v, want no action at all", v)
	}
}

// A row that says 0 while the hub holds items is a lost row, not an instruction to delete
// them. Measured on the live fleet: `agricultural-science-pack` 0 against 2,000 in the hub,
// and the apply deleted the 2,000.
func TestEdgeZeroRowNeverEmptiesAHub(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "agricultural-science-pack", "normal", 0, "pod")

	v := judged(t, "nauvis", "planet", "agricultural-science-pack", 2000)
	if v.Correct {
		t.Fatalf("verdict = %+v: a lost row must not be enforced over a full hub", v)
	}
	if v.Shutdown {
		t.Errorf("verdict = %+v: a lost row is not a runaway either", v)
	}
	if !strings.Contains(v.Reason, "rebuild the ledger") {
		t.Errorf("reason = %q, want it to say what to do", v.Reason)
	}
}

// Zero on both sides is genuine agreement, not a lost row: it must stay silent.
func TestEdgeZeroOnBothSidesAgrees(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "gleba", "planet", "agricultural-science-pack", "normal", 0, "pod")

	v := judged(t, "gleba", "planet", "agricultural-science-pack", 0)
	if v.Correct || v.Shutdown || v.Reason != "" {
		t.Fatalf("verdict = %+v, want silence", v)
	}
}

// A row recorded as 0 can still be raised when the ledger is rebuilt to a real count: the
// refusal is about never *emptying* a hub, not about never writing to one.
func TestEdgeZeroRowStillTakesARealCount(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "agricultural-science-pack", "normal", 2000, "build")

	v := judged(t, "nauvis", "planet", "agricultural-science-pack", 0)
	if !v.Correct || v.Count != 2000 {
		t.Fatalf("verdict = %+v, want the hub raised to the rebuilt 2000", v)
	}
}

// --- the runaway guard ------------------------------------------------------------------

// The operator's own example: 110,342 against a request of 10,338 is 10.67x, and it stops the
// instance rather than being written over.
func TestEdgeRunawayStopsTheInstance(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "space-science-pack", "normal", 10338, "state")
	setRequestRow(t, "nauvis", "planet", "space-science-pack", "normal", 10338)
	climbingFor(t, "nauvis", "planet", "space-science-pack", 10338, 110342)

	v := judged(t, "nauvis", "planet", "space-science-pack", 110342)
	if !v.Shutdown {
		t.Fatalf("verdict = %+v, want a shutdown", v)
	}
	for _, want := range []string{"10.67x", "100,004"} {
		if !strings.Contains(v.Reason, want) {
			t.Errorf("reason = %q, want it to contain %q", v.Reason, want)
		}
	}
	if v.Correct {
		t.Error("a runaway must not also be corrected: the instance is being stopped")
	}
}

// Exactly at the threshold is a runaway; just under it is cargo. The boundary is the whole
// point of naming the factor, so both sides are pinned.
func TestEdgeRunawayThreshold(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "calcite", "normal", 1000, "state")
	setRequestRow(t, "nauvis", "planet", "calcite", "normal", 1000)

	climbingFor(t, "nauvis", "planet", "calcite", 1000, 3000)
	if v := judged(t, "nauvis", "planet", "calcite", 3000); !v.Shutdown {
		t.Errorf("exactly %vx = %+v, want a shutdown", ledgerRunawayFactor, v)
	}
	if v := judged(t, "nauvis", "planet", "calcite", 2900); v.Shutdown {
		t.Errorf("just under the factor = %+v, want a correction only", v)
	}
}

// An item with no request row has no limit to be a multiple of, so it is corrected rather than
// stopped: the guard must not invent a limit.
func TestEdgeNoRequestMeansNoRunaway(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "spoilage", "normal", 100, "state")

	v := judged(t, "nauvis", "planet", "spoilage", 100000)
	if v.Shutdown {
		t.Fatalf("verdict = %+v, want a correction: there is no request to be a multiple of", v)
	}
	if !v.Correct {
		t.Error("it is still corrected to the ledger")
	}
}

// Downward direction: a hub far *below* the ledger is a big write but not a runaway, because
// the guard only stops a hub that holds too much.
func TestEdgeFarBelowIsARaiseNotAShutdown(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "calcite", "normal", 80500, "state")
	setRequestRow(t, "nauvis", "planet", "calcite", "normal", 80500)

	v := judged(t, "nauvis", "planet", "calcite", 1)
	if v.Shutdown {
		t.Fatalf("verdict = %+v: refilling a hub is not a runaway", v)
	}
	if !v.Correct || v.Count != 80500 {
		t.Errorf("verdict = %+v, want it raised to 80500", v)
	}
}

// --- keys, qualities, negatives --------------------------------------------------------

// Quality is part of the key: an uncommon row must not be answered with the normal count.
func TestEdgeQualityIsPartOfTheKey(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "iron-plate", "normal", 1000, "state")
	newLedgerRow(t, "nauvis", "planet", "iron-plate", "uncommon", 50, "state")

	known, recorded := ledgerCargoRow("nauvis", "planet", "iron-plate", "uncommon")
	v := judgeLedgerItem("nauvis", "planet", "iron-plate", "uncommon", 0, known, recorded)
	if !recorded || v.Count != 50 {
		t.Fatalf("verdict = %+v recorded=%v, want the uncommon 50", v, recorded)
	}
}

// An empty planet or item is not a reading: it used to be handled by callers, and a guard that
// answered it would write to a hub named "".
func TestEdgeEmptyArgumentsDoNothing(t *testing.T) {
	newLedgerProfile(t)

	for _, v := range []ledgerGuardVerdict{
		judgeLedgerItem("", "planet", "iron-plate", "normal", 10, 5, true),
		judgeLedgerItem("nauvis", "planet", "", "normal", 10, 5, true),
	} {
		if v.Correct || v.Shutdown {
			t.Errorf("verdict = %+v, want no action for an incomplete reading", v)
		}
	}
}

// A negative reading is not a count: a hub cannot hold minus ten spidertrons, so it must not be
// written or measured.
func TestEdgeNegativeReadingIsIgnored(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "nauvis", "planet", "spidertron", "normal", 10, "state")

	known, recorded := ledgerCargoRow("nauvis", "planet", "spidertron", "normal")
	v := judgeLedgerItem("nauvis", "planet", "spidertron", "normal", -5, known, recorded)
	if v.Correct || v.Shutdown {
		t.Fatalf("verdict = %+v, want no action for a negative reading", v)
	}
}

// --- building a ledger ----------------------------------------------------------------

// The build takes the least of the two sides per item, and does not take one side's count for
// an item the other also reported.
func TestEdgeBuildTakesTheLeastPerItem(t *testing.T) {
	newLedgerProfile(t)

	ledgerBuildCargoFromLeast("nauvis",
		platformItemList{
			{Item: "space-science-pack", Quality: "normal", Count: 50000},
			{Item: "calcite", Quality: "normal", Count: 65624},
			{Item: "stone", Quality: "normal", Count: 60000},
		},
		platformItemList{
			{Item: "space-science-pack", Quality: "normal", Count: 470924},
			{Item: "calcite", Quality: "normal", Count: 82996},
			{Item: "stone", Quality: "normal", Count: 40000},
		})

	want := map[string]int64{"space-science-pack": 50000, "calcite": 65624, "stone": 40000}
	for item, expected := range want {
		if got, ok := ledgerCargoRow("nauvis", "planet", item, "normal"); !ok || got != expected {
			t.Errorf("%s = %d, want the least %d", item, got, expected)
		}
	}
}

// An empty side does not mean "the item is zero": the other side is the only reading, and a
// build that took 0 from the empty side would ship an empty ledger.
func TestEdgeBuildIgnoresAnEmptySide(t *testing.T) {
	newLedgerProfile(t)

	ledgerBuildCargoFromLeast("aquilo", platformItemList{},
		platformItemList{{Item: "holmium-plate", Quality: "normal", Count: 10000}})

	if got, ok := ledgerCargoRow("aquilo", "planet", "holmium-plate", "normal"); !ok || got != 10000 {
		t.Errorf("= %d, want 10000 from the only side that reported it", got)
	}
}

// A build with nothing on either side writes nothing at all, rather than an empty ledger that
// would then be enforced.
func TestEdgeBuildWithNoReadingsWritesNothing(t *testing.T) {
	newLedgerProfile(t)

	ledgerBuildCargoFromLeast("gleba", platformItemList{}, platformItemList{})

	if _, ok := ledgerCargoRow("gleba", "planet", "iron-plate", "normal"); ok {
		t.Error("an empty build must not create a row")
	}
}

// --- how authoritative a row is --------------------------------------------------------

// A row that a build or a sync wrote is authoritative; one that a pod delta drove to 0 is not.
// Both are recorded, so the guard's own rule -- never empty a hub -- is what separates them.
func TestEdgeRecordedButZeroIsNotAuthoritative(t *testing.T) {
	newLedgerProfile(t)
	newLedgerRow(t, "gleba", "planet", "biter-egg", "normal", 0, "pod")

	known, recorded := ledgerCargoRow("gleba", "planet", "biter-egg", "normal")
	if !recorded {
		t.Fatal("the zero row is recorded, that is the point")
	}
	if known != 0 {
		t.Fatalf("known = %d, want 0", known)
	}
	v := judgeLedgerItem("gleba", "planet", "biter-egg", "normal", 100, known, recorded)
	if v.Correct {
		t.Error("a zero row must not be enforced over a hub holding 100")
	}
}
