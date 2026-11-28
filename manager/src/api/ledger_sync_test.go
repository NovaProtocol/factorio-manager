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
