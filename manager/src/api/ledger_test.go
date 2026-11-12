package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

func TestLedgerAppliesCargoAndSnapshots(t *testing.T) {
	root := t.TempDir()
	profile.SetRoot(root)
	paths := profile.PathsFor("test")
	for _, dir := range []string{paths.Dir, paths.MetaDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	setCurrentProfile(paths)
	defer setCurrentProfile(profile.Paths{})
	ledgerReset()
	defer ledgerReset()

	state := connectorState{
		Planet:      "nauvis",
		Role:        "planet",
		Exists:      true,
		Hub:         true,
		HasCargo:    true,
		HasRequests: true,
		Cargo: platformItemList{
			{Item: "stone", Quality: "normal", Count: 1000},
			{Item: "stone", Quality: "normal", Count: 100},
			{Item: "stone", Quality: "uncommon", Count: 20},
		},
		Incoming: platformRequestList{{Item: "iron-plate", Quality: "normal", Count: 50}},
		Bays:     intPtr(2),
		Layout:   "base",
	}
	if err := ledgerApplyState(state); err != nil {
		t.Fatal(err)
	}
	if err := ledgerCheckDBFile(ledgerPath()); err != nil {
		t.Fatal(err)
	}
	items, err := ledgerManifest("nauvis", "planet")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 cargo rows, got %#v", items)
	}
	total, err := ledgerTotal("nauvis", "planet")
	if err != nil || total != 1120 {
		t.Fatalf("total=%d err=%v", total, err)
	}
	snapshot := filepath.Join(t.TempDir(), "ledger.db")
	if err := ledgerSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	if err := ledgerCheckDBFile(snapshot); err != nil {
		t.Fatal(err)
	}
}

func TestLedgerPodIsIdempotent(t *testing.T) {
	root := t.TempDir()
	profile.SetRoot(root)
	paths := profile.PathsFor("test")
	for _, dir := range []string{paths.Dir, paths.MetaDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	setCurrentProfile(paths)
	defer setCurrentProfile(profile.Paths{})
	ledgerReset()
	defer ledgerReset()

	if err := ledgerSetItem("nauvis", "planet", "stone", "normal", 1000, "state"); err != nil {
		t.Fatal(err)
	}
	cargo := platformItemList{{Item: "stone", Quality: "normal", Count: 100}}
	if err := ledgerApplyPod("pod-1", "nauvis", "planet", "add", cargo); err != nil {
		t.Fatal(err)
	}
	if err := ledgerApplyPod("pod-1", "nauvis", "planet", "add", cargo); err != nil {
		t.Fatal(err)
	}
	count, ok := ledgerItemCount("nauvis", "planet", "stone", "normal")
	if !ok || count != 1100 {
		t.Fatalf("count=%d ok=%v, want 1100", count, ok)
	}
}
