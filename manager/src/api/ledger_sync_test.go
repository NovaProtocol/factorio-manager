package api

import "testing"

// A space probe must repair the *space* row, while the hub is corrected from the planet side.
//
// The bug: the probe was compared against the planet row only, so the space row was never
// written by this path. It kept whatever it last held while the hub followed the planet
// side, and the two disagreed forever with nothing to notice it. Real fleets drifted to 9x
// the request on the space rows this way.
//
// The value written into the row is the canonical count, never the drifted one: comparing
// against the space row and then correcting the hub from it would push 470,924 items into a
// hub that legitimately holds 50,000.
func TestSpaceProbeRepairsTheSpaceRowFromTheCanonicalCount(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("nauvis", "planet", "space-science-pack", "normal", 50000, "state"); err != nil {
		t.Fatal(err)
	}
	if err := ledgerSetItem("nauvis", "space", "space-science-pack", "normal", 470924, "state"); err != nil {
		t.Fatal(err)
	}

	// What handleConnectorUDP does with a space probe: compare against the planet side, then
	// record the canonical count on the side the probe came from.
	canonical, found := ledgerItemCount("nauvis", "planet", "space-science-pack", "normal")
	if !found || canonical != 50000 {
		t.Fatalf("planet canonical = %d, want 50000", canonical)
	}
	ledgerRecordCargoItem("space", "nauvis", "space-science-pack", "normal", canonical)

	if got, _ := ledgerItemCount("nauvis", "space", "space-science-pack", "normal"); got != 50000 {
		t.Fatalf("space row = %d after the probe, want the canonical 50000, not the drifted value", got)
	}
	if got, _ := ledgerItemCount("nauvis", "planet", "space-science-pack", "normal"); got != 50000 {
		t.Fatalf("planet row = %d, must not be touched", got)
	}
}

// A hub the startup sync rewrote must have its ledger row rewritten with it.
//
// Only the drift-correction path ever wrote a row, and it writes the planet side, so a space
// hub rewritten from the planet's cargo left its own row at whatever it held before -- the
// ledger and the hub disagreeing from then on with nothing to notice it.
func TestRecordCargoWritesTheNamedSide(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("aquilo", "space", "carbon-fiber", "normal", 56608, "state"); err != nil {
		t.Fatal(err)
	}

	// The startup sync rewrites the space hub to the planet's cargo (15,000).
	ledgerRecordCargo("space", "aquilo", platformItemList{
		{Item: "carbon-fiber", Quality: "normal", Count: 15000},
	})

	if got, _ := ledgerItemCount("aquilo", "space", "carbon-fiber", "normal"); got != 15000 {
		t.Fatalf("space row = %d, want 15000 after the sync rewrote the hub", got)
	}

	if err := ledgerSetItem("aquilo", "planet", "carbon-fiber", "normal", 15000, "state"); err != nil {
		t.Fatal(err)
	}
	if got, _ := ledgerItemCount("aquilo", "planet", "carbon-fiber", "normal"); got != 15000 {
		t.Fatalf("planet row = %d, want 15000", got)
	}
}

// A hub holding several stacks of one item is one row, not a rejected second insert.
func TestRecordCargoAggregatesStacks(t *testing.T) {
	newLedgerProfile(t)

	ledgerRecordCargo("planet", "gleba", platformItemList{
		{Item: "iron-plate", Quality: "normal", Count: 400},
		{Item: "iron-plate", Quality: "normal", Count: 600},
		{Item: "iron-plate", Quality: "uncommon", Count: 50},
	})

	if got, _ := ledgerItemCount("gleba", "planet", "iron-plate", "normal"); got != 1000 {
		t.Errorf("normal iron-plate = %d, want 1000", got)
	}
	if got, _ := ledgerItemCount("gleba", "planet", "iron-plate", "uncommon"); got != 50 {
		t.Errorf("uncommon iron-plate = %d, want 50 (quality is part of the key)", got)
	}
}

// A pod delta belongs to the side that emitted it, and to that side alone.
//
// It used to be applied to both sides, which is the root of the over-supply: a delta and an
// absolute write describe different things. The delta moves the row it came from; the
// counterpart's row is that hub's own measurement. Applying one hub's change to the other's
// row as well made the pair drift with every pod, without bound.
func TestPodDeltaMovesOnlyItsOwnSide(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("nauvis", "planet", "biter-egg", "normal", 500, "state"); err != nil {
		t.Fatal(err)
	}
	if err := ledgerSetItem("nauvis", "space", "biter-egg", "normal", 500, "state"); err != nil {
		t.Fatal(err)
	}

	// The space hub ships 100 away.
	if err := ledgerApplyPod("pod-1", "nauvis", "space", "remove",
		platformItemList{{Item: "biter-egg", Quality: "normal", Count: 100}}); err != nil {
		t.Fatal(err)
	}

	if got, _ := ledgerCargoRow("nauvis", "space", "biter-egg", "normal"); got != 400 {
		t.Errorf("space row = %d, want 400: the delta is its own change", got)
	}
	if got, _ := ledgerCargoRow("nauvis", "planet", "biter-egg", "normal"); got != 500 {
		t.Errorf("planet row = %d, want 500 untouched: the other hub did not move", got)
	}
}

// A delta replayed is applied once. The event id is the key, and the mod replays for 60s.
func TestPodDeltaIsIdempotent(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("nauvis", "space", "biter-egg", "normal", 500, "state"); err != nil {
		t.Fatal(err)
	}
	delta := platformItemList{{Item: "biter-egg", Quality: "normal", Count: 100}}
	for i := 0; i < 5; i++ {
		if err := ledgerApplyPod("pod-1", "nauvis", "space", "remove", delta); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := ledgerCargoRow("nauvis", "space", "biter-egg", "normal"); got != 400 {
		t.Errorf("space row = %d, want 400 after five replays of one event", got)
	}
}

// A replayed pod must not be applied twice, and the replay is the normal case.
//
// A pod push carries the last ten events with it, so one event is delivered repeatedly for a
// minute. The ledger delta used to be applied before the dedupe, so each replay added the
// delta again: measured on vulcanus, a batch of ten 500-calcite events re-applied every ten
// ticks left the hub 16,500 calcite over the ledger that had just corrected it.
//
// The event id is the idempotency key, and ledgerApplyPod honours it. This pins the arithmetic:
// the same id, applied many times, moves the row once.
func TestReplayedPodAppliesOnce(t *testing.T) {
	newLedgerProfile(t)

	if err := ledgerSetItem("vulcanus", "planet", "calcite", "normal", 45880, "state"); err != nil {
		t.Fatal(err)
	}
	delta := platformItemList{
		{Item: "calcite", Quality: "normal", Count: 500},
		{Item: "calcite", Quality: "normal", Count: 500},
	}
	// The same event, delivered the way the replay delivers it.
	for i := 0; i < 10; i++ {
		if err := ledgerApplyPod("vulcanus:402861868:add:vulcanus", "vulcanus", "planet", "add", delta); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := ledgerCargoRow("vulcanus", "planet", "calcite", "normal"); got != 46880 {
		t.Errorf("calcite = %d, want 46880: one event, one application", got)
	}
}
