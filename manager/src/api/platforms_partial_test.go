package api

import "testing"

func TestPartialPlatformMetaKeepsUnmentionedPlatforms(t *testing.T) {
	freshPlatformStore()
	platformState.ingestMeta("space", []platformMeta{
		{Index: 1, Name: "A", State: "1"},
		{Index: 2, Name: "B", State: "1"},
	})
	platformState.ingestMetaPartial("space", []platformMeta{
		{Index: 1, Name: "A", State: "4", Location: "nauvis"},
	})

	if platformState.instances["space"][platformKey("B", 2)] == nil {
		t.Fatal("a partial update pruned the platform it did not mention")
	}
	if got := platformState.instances["space"][platformKey("A", 1)].Meta.State; got != "4" {
		t.Fatalf("the changed platform was not updated: %q", got)
	}

	platformState.ingestMeta("space", []platformMeta{{Index: 1, Name: "A", State: "4"}})
	if platformState.instances["space"][platformKey("B", 2)] != nil {
		t.Fatal("a full update did not prune the missing platform")
	}
}

func TestPositionStreamUpdatesDistanceWithoutDroppingMeta(t *testing.T) {
	freshPlatformStore()
	platformState.ingestMeta("space", []platformMeta{
		{Index: 1, Name: "A", State: "1", Bays: intPtr(4), Layout: "layout"},
	})
	platformState.ingestPositions("space", []platformMeta{
		{Index: 1, Name: "A", State: "4", Location: "vulcanus", Distance: 0.4, Paused: true},
	})

	copy := platformState.instances["space"][platformKey("A", 1)]
	if copy == nil {
		t.Fatal("the position update removed the platform")
	}
	if copy.Meta.Distance != 0.4 || copy.Meta.Location != "vulcanus" || !copy.Meta.Paused {
		t.Fatalf("position fields were not applied: %#v", copy.Meta)
	}
	if copy.Meta.Bays == nil || *copy.Meta.Bays != 4 || copy.Meta.Layout != "layout" {
		t.Fatalf("position update erased meta fields: %#v", copy.Meta)
	}
}

func intPtr(value int) *int { return &value }
