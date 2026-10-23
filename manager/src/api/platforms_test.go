package api

import (
	"encoding/json"
	"testing"
	"time"
)

func TestDiffItemsIsSignedAndQualityAware(t *testing.T) {
	space := []platformItem{
		{Item: "copper-plate", Quality: "normal", Count: 100},
		{Item: "iron-plate", Quality: "rare", Count: 10},
	}
	copy := []platformItem{
		{Item: "copper-plate", Quality: "normal", Count: 60},
		{Item: "iron-plate", Quality: "rare", Count: 14},
		{Item: "steel-plate", Quality: "normal", Count: 5},
	}

	diff := diffItems(space, copy)
	if len(diff) != 3 {
		t.Fatalf("expected 3 differences, got %#v", diff)
	}

	byItem := map[string]int64{}
	for _, item := range diff {
		byItem[item.Item+"|"+item.Quality] = item.Count
	}

	if byItem["copper-plate|normal"] != 40 {
		t.Errorf("copper-plate should need 40 more, got %d", byItem["copper-plate|normal"])
	}
	if byItem["iron-plate|rare"] != -4 {
		t.Errorf("rare iron-plate should be 4 over, got %d", byItem["iron-plate|rare"])
	}
	if byItem["steel-plate|normal"] != -5 {
		t.Errorf("steel-plate should be removed, got %d", byItem["steel-plate|normal"])
	}
}

func TestSameRequests(t *testing.T) {
	a := []platformRequest{{Item: "copper-plate", Quality: "normal", Count: 100, MaxCount: 100}}
	b := []platformRequest{{Item: "copper-plate", Quality: "normal", Count: 100, MaxCount: 100}}
	if !sameRequests(a, b) {
		t.Fatal("identical requests should compare equal")
	}
	b[0].Count = 99
	if sameRequests(a, b) {
		t.Fatal("a changed count should compare different")
	}
}

func freshPlatformStore() {
	platformState = &platformStore{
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

func TestPlatformUDPReassemblesPages(t *testing.T) {
	freshPlatformStore()

	meta := map[string]any{
		"kind": "platform_meta", "instance": "space", "origin_epoch": "boot-1", "seq": 1,
		"platforms": []map[string]any{{"index": 2, "name": "Hauler", "state": "docked", "bays": 4}},
	}
	raw, _ := json.Marshal(meta)
	handlePlatformUDP(raw)

	page := func(cursor int, done bool, items []map[string]any) []byte {
		payload := map[string]any{
			"kind": "platform_hub_dump", "instance": "space", "origin_epoch": "boot-1", "seq": cursor + 2,
			"platform": map[string]any{"index": 2, "name": "Hauler"},
			"cursor":   cursor, "next": cursor + 60, "total": 120, "done": done, "hash": 99,
			"cargo": items,
		}
		if cursor == 0 {
			payload["requests"] = []map[string]any{{"item": "copper-plate", "quality": "normal", "count": 100}}
		}
		raw, _ := json.Marshal(payload)
		return raw
	}

	handlePlatformUDP(page(0, false, []map[string]any{{"item": "copper-plate", "quality": "normal", "count": 60}}))
	handlePlatformUDP(page(60, true, []map[string]any{{"item": "iron-plate", "quality": "normal", "count": 40}}))

	platformState.mu.RLock()
	copy := platformState.instances["space"][platformKey("Hauler", 2)]
	platformState.mu.RUnlock()
	if copy == nil {
		t.Fatal("the platform was not stored")
	}
	if len(copy.Cargo) != 2 {
		t.Fatalf("expected both pages, got %#v", copy.Cargo)
	}
	if len(copy.Requests) != 1 || copy.Requests[0].Count != 100 {
		t.Errorf("the first page's requests were not kept: %#v", copy.Requests)
	}
	if copy.Meta.Name != "Hauler" {
		t.Errorf("meta was not merged: %#v", copy.Meta)
	}
}

func TestMetaKeepsDuplicateNamesAndPrunes(t *testing.T) {
	freshPlatformStore()

	push := func(entries ...map[string]any) {
		raw, _ := json.Marshal(map[string]any{
			"kind": "platform_meta", "instance": "space", "origin_epoch": "boot-1", "seq": 1,
			"platforms": entries,
		})
		handlePlatformUDP(raw)
	}

	push(
		map[string]any{"index": 1, "name": "Calcite"},
		map[string]any{"index": 2, "name": "Calcite"},
	)
	if got := len(platformState.instances["space"]); got != 2 {
		t.Fatalf("both platforms with the same name should be kept, got %d", got)
	}

	push(map[string]any{"index": 1, "name": "Calcite"})
	platformState.mu.RLock()
	defer platformState.mu.RUnlock()
	if got := len(platformState.instances["space"]); got != 1 {
		t.Fatalf("a meta push should prune what it no longer lists, got %d", got)
	}
	if platformState.instances["space"][platformKey("Calcite", 2)] != nil {
		t.Fatal("the removed platform is still in the store")
	}
}

func TestAuditDiff(t *testing.T) {
	freshPlatformStore()

	platformState.ingestAudit("space", map[string]int64{"copper-plate|normal": 100})
	platformState.ingestAudit("nauvis", map[string]int64{"copper-plate|normal": 70, "iron-plate|normal": 5})

	diff := platformState.auditDiff["nauvis"]
	if diff["copper-plate|normal"] != -30 {
		t.Errorf("copper should be 30 missing, got %d", diff["copper-plate|normal"])
	}
	if diff["iron-plate|normal"] != 5 {
		t.Errorf("iron should be 5 over, got %d", diff["iron-plate|normal"])
	}
}

func TestEpochChangeClearsInstance(t *testing.T) {
	freshPlatformStore()

	meta := func(epoch string) []byte {
		raw, _ := json.Marshal(map[string]any{
			"kind": "platform_meta", "instance": "nauvis", "origin_epoch": epoch, "seq": 1,
			"platforms": []map[string]any{{"index": 1, "name": "Old", "state": "docked"}},
		})
		return raw
	}

	handlePlatformUDP(meta("boot-1"))
	handlePlatformUDP(meta("boot-2"))

	platformState.mu.RLock()
	defer platformState.mu.RUnlock()
	if len(platformState.instances["nauvis"]) != 1 {
		t.Fatalf("expected the new boot's platform, got %#v", platformState.instances["nauvis"])
	}
}
