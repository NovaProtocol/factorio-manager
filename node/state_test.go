package main

import (
	"fmt"
	"testing"
	"time"
)

// The queue wins over the loop's own housekeeping. That is the rule the whole
// design rests on -- a manager polling hard must not be able to starve an actual
// command -- so it is asserted directly rather than inferred from behaviour.
func TestIdleOnlyWhenNothingIsQueued(t *testing.T) {
	node := &Node{interval: time.Second}

	if !node.idle(0) {
		t.Error("an empty queue with a stale pass should be idle")
	}
	if node.idle(1) {
		t.Error("a queued job must stop housekeeping, however stale the pass is")
	}

	node.lastHousekeep = time.Now()
	if node.idle(0) {
		t.Error("a pass inside the interval should not run again immediately")
	}
}

// The game cannot tell an empty array from an empty table, so both shapes have to
// be understood: a decoder that knows only one of them loses a whole technology
// list without failing.
func TestDecodeListAcceptsBothShapes(t *testing.T) {
	cases := map[string][]string{
		`["a","b"]`:           {"a", "b"},
		`{"1":"a"}`:           {"a"},
		`{}`:                  nil,
		`[]`:                  nil,
		`null`:                nil,
		`["solo"]`:            {"solo"},
		``:                    nil,
		`"not a list"`:        nil,
		`{"x":"y","z" : "w"}`: {"y", "w"},
	}

	for raw, want := range cases {
		got, err := decodeList([]byte(raw))
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if len(got) != len(want) {
			t.Errorf("%q decoded to %v, want %v", raw, got, want)
		}
	}
}

// Paging assembles the whole tree, and stops when a page comes back empty even if
// the count says otherwise -- trusting the count alone is how a mismatch loops
// forever.
func TestReadResearchPagesAssembles(t *testing.T) {
	total := 150
	calls := 0

	call := func(fn string, args ...any) (string, error) {
		if fn != "research_state" {
			return "", fmt.Errorf("unexpected call %s", fn)
		}

		calls++
		offset := args[0].(map[string]any)["offset"].(int)
		limit := args[0].(map[string]any)["limit"].(int)

		end := offset + limit
		if end > total {
			end = total
		}

		items := "["
		for i := offset; i < end; i++ {
			if i > offset {
				items += ","
			}
			items += fmt.Sprintf("%q", fmt.Sprintf("tech-%03d", i))
		}
		items += "]"

		return fmt.Sprintf(`{"items":%s,"count":%d,"total":%d,"current":"t","progress":0.5,"tick":9}`,
			items, end-offset, total), nil
	}

	research, err := readResearchPages(call)
	if err != nil {
		t.Fatal(err)
	}

	if len(research.Researched) != total {
		t.Fatalf("assembled %d technologies, want %d", len(research.Researched), total)
	}
	if research.Researched[0] != "tech-000" || research.Researched[total-1] != "tech-149" {
		t.Errorf("pages were assembled out of order: %s .. %s",
			research.Researched[0], research.Researched[total-1])
	}
	if research.Current != "t" || research.Progress != 0.5 || research.Tick != 9 {
		t.Errorf("the page's own fields were lost: %+v", research)
	}
	if calls != 3 {
		t.Errorf("made %d calls for %d items in pages of 64, want 3", calls, total)
	}
}

// A count that disagrees with the data must not spin.
func TestReadResearchPagesStopsOnAnEmptyPage(t *testing.T) {
	calls := 0

	call := func(fn string, args ...any) (string, error) {
		calls++
		if calls == 1 {
			return `{"items":["a","b"],"count":2,"total":900,"current":"","progress":0,"tick":1}`, nil
		}
		return `{"items":{},"count":0,"total":900,"current":"","progress":0,"tick":1}`, nil
	}

	research, err := readResearchPages(call)
	if err != nil {
		t.Fatal(err)
	}

	if calls != 2 {
		t.Errorf("made %d calls, want 2 before the empty page ended it", calls)
	}
	if len(research.Researched) != 2 {
		t.Errorf("kept %d technologies, want 2", len(research.Researched))
	}
}

// An empty technology list is a legitimate answer, not an error.
func TestReadResearchPagesHandlesAnEmptyTree(t *testing.T) {
	call := func(string, ...any) (string, error) {
		return `{"items":{},"count":0,"total":0,"current":"","progress":0,"tick":1}`, nil
	}

	research, err := readResearchPages(call)
	if err != nil {
		t.Fatal(err)
	}
	if len(research.Researched) != 0 {
		t.Errorf("got %d technologies, want none", len(research.Researched))
	}
}

// The event buffer drains once, and bounded.
func TestTakeEventsDrainsOnce(t *testing.T) {
	node := testNode(t)

	node.events.events = []Event{{Kind: "joined", Player: "someone"}}

	first := node.takeEvents()
	if len(first) != 1 {
		t.Fatalf("first drain returned %d events, want 1", len(first))
	}

	second := node.takeEvents()
	if len(second) != 0 {
		t.Errorf("second drain returned %d events, want none", len(second))
	}

	// An empty drain is an empty list, not null: the manager decodes it either way,
	// but a page rendering null is a page that shows nothing.
	if node.takeEvents() == nil {
		t.Error("an empty drain returned nil, want an empty list")
	}
}

// With nobody connected the game renders the player list as {} rather than [], so
// "no players" must decode as no players and not as a failed poll.
func TestDecodePlayersAcceptsBothShapes(t *testing.T) {
	none, err := decodePlayers([]byte(`{}`))
	if err != nil {
		t.Fatalf("an empty table failed: %v", err)
	}
	if len(none) != 0 {
		t.Errorf("an empty table produced %d players", len(none))
	}

	empty, err := decodePlayers([]byte(`[]`))
	if err != nil || len(empty) != 0 {
		t.Errorf("an empty array gave %d players, err=%v", len(empty), err)
	}

	list, err := decodePlayers([]byte(`[{"name":"someone","admin":true}]`))
	if err != nil || len(list) != 1 || list[0].Name != "someone" || !list[0].Admin {
		t.Errorf("an array of players came back as %+v, err=%v", list, err)
	}

	keyed, err := decodePlayers([]byte(`{"1":{"name":"someone"}}`))
	if err != nil || len(keyed) != 1 || keyed[0].Name != "someone" {
		t.Errorf("a keyed table came back as %+v, err=%v", keyed, err)
	}
}
