package api

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newPlatformTestStore(t *testing.T, path string) *platformStore {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&platformInstanceRow{}, &platformInventoryRow{}, &platformAuditRow{}); err != nil {
		t.Fatal(err)
	}
	return &platformStore{
		db:         db,
		instances:  map[string]map[string]*platformCopy{},
		audits:     map[string]map[string]int64{},
		auditDiff:  map[string]map[string]int64{},
		auditAt:    map[string]time.Time{},
		updated:    map[string]time.Time{},
		epoch:      map[string]string{},
		seq:        map[string]uint64{},
		assembling: map[string]*hubAssembly{},
	}
}

func TestPlatformStorePersistsInSQLite(t *testing.T) {
	old := platformState
	t.Cleanup(func() { platformState = old })
	platformState = newPlatformTestStore(t, filepath.Join(t.TempDir(), "platforms.db"))

	platformState.ingestMeta("space", []platformMeta{{Index: 2, Name: "Hauler", State: "4", Location: "nauvis"}})
	platformState.ingestDump(platformDump{
		Instance: "space",
		Platform: struct {
			Index uint32 `json:"index"`
			Name  string `json:"name"`
		}{Index: 2, Name: "Hauler"},
		Done:     true,
		Hash:     99,
		Cargo:    platformItemList{{Item: "copper-plate", Quality: "normal", Count: 120}},
		Requests: platformRequestList{{Item: "iron-plate", Quality: "normal", Count: 50}},
	})
	platformState.ingestAudit("space", map[string]int64{"copper-plate|normal": 120})
	platformState.ingestAudit("aquilo", map[string]int64{"copper-plate|normal": 120})
	platformState.save()

	loaded := newPlatformTestStore(t, filepath.Join(t.TempDir(), "unused.db"))
	loaded.db = platformState.db
	loaded.load()

	copy := loaded.instances["space"][platformKey("Hauler", 2)]
	if copy == nil {
		t.Fatal("platform did not load from sqlite")
	}
	if len(copy.Cargo) != 1 || copy.Cargo[0].Count != 120 {
		t.Fatalf("cargo did not round-trip: %#v", copy.Cargo)
	}
	if len(copy.Requests) != 1 || copy.Requests[0].Item != "iron-plate" {
		t.Fatalf("requests did not round-trip: %#v", copy.Requests)
	}
	if loaded.auditAt["aquilo"].IsZero() {
		t.Fatal("audit timestamp did not round-trip")
	}
	if loaded.updated["space"].IsZero() {
		t.Fatal("instance timestamp did not round-trip")
	}
}

func TestAuditDiffIsHiddenWhenEitherSideIsStale(t *testing.T) {
	old := platformState
	t.Cleanup(func() { platformState = old })
	platformState = newPlatformTestStore(t, filepath.Join(t.TempDir(), "platforms.db"))

	now := time.Now().UTC()
	platformState.audits["space"] = map[string]int64{"copper-plate|normal": 100}
	platformState.audits["aquilo"] = map[string]int64{"copper-plate|normal": 70}
	platformState.auditAt["space"] = now
	platformState.auditAt["aquilo"] = now
	if diff := platformState.liveAuditDiff("aquilo", now); diff["copper-plate|normal"] != -30 {
		t.Fatalf("expected live diff, got %#v", diff)
	}

	platformState.auditAt["aquilo"] = now.Add(-time.Minute)
	if diff := platformState.liveAuditDiff("aquilo", now); diff != nil {
		t.Fatalf("stale audit must not report drift, got %#v", diff)
	}
}
