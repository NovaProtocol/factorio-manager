package node

import (
	"fmt"
	"testing"
)

// The level list pages, and assembles into one map.
//
// It is a separate read from the technology list because an infinite research is advanced
// rather than finished: it never appears in the researched list, so its level was never
// reported at all. That omission is what let one planet sit twenty levels above the rest.
func TestReadResearchLevelsAssembles(t *testing.T) {
	total := 150
	calls := 0

	call := func(fn string, args ...any) (string, error) {
		if fn != "research_levels" {
			t.Fatalf("asked for %q, want research_levels", fn)
		}
		calls++

		page := args[0].(map[string]any)
		offset, limit := page["offset"].(int), page["limit"].(int)

		items := ""
		count := 0
		for index := offset; index < offset+limit && index < total; index++ {
			if count > 0 {
				items += ","
			}
			// Every other technology is locked, so readiness has to survive the paging.
			items += fmt.Sprintf(`{"name":"tech-%03d","level":%d,"ready":%t}`, index, index%40, index%2 == 0)
			count++
		}
		return fmt.Sprintf(`{"items":[%s],"count":%d,"total":%d}`, items, count, total), nil
	}

	levels, ready, err := readResearchLevelPages(call)
	if err != nil {
		t.Fatal(err)
	}

	if len(levels) != total {
		t.Fatalf("assembled %d technologies, want %d", len(levels), total)
	}
	if len(ready) != total {
		t.Fatalf("assembled readiness for %d technologies, want %d", len(ready), total)
	}
	if calls != 3 {
		t.Errorf("made %d calls for %d items in pages of 64, want 3", calls, total)
	}
	if levels["tech-000"] != 0 || levels["tech-149"] != 149%40 {
		t.Errorf("the assembled map lost entries: tech-000=%d tech-149=%d",
			levels["tech-000"], levels["tech-149"])
	}
	if !ready["tech-000"] {
		t.Error("tech-000 was reported ready and the map does not say so")
	}
	if ready["tech-149"] {
		t.Error("tech-149 was reported locked and the map says it is ready")
	}
}

// A count that disagrees with the data must not spin, and an empty tree is a legitimate
// answer rather than an error -- a fresh world has no infinite research yet.
func TestReadResearchLevelsStopsOnAnEmptyPage(t *testing.T) {
	calls := 0

	call := func(string, ...any) (string, error) {
		calls++
		if calls == 1 {
			return `{"items":[{"name":"a","level":2,"ready":true},{"name":"b","level":3,"ready":false}],"count":2,"total":900}`, nil
		}
		return `{"items":{},"count":0,"total":900}`, nil
	}

	levels, ready, err := readResearchLevelPages(call)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("made %d calls, want 2 before the empty page ended it", calls)
	}
	if len(levels) != 2 {
		t.Errorf("kept %d technologies, want 2", len(levels))
	}
	if !ready["a"] || ready["b"] {
		t.Errorf("readiness came back as %v, want a=true b=false", ready)
	}

	empty := func(string, ...any) (string, error) {
		return `{"items":{},"count":0,"total":0}`, nil
	}
	levels, ready, err = readResearchLevelPages(empty)
	if err != nil {
		t.Fatal(err)
	}
	if len(levels) != 0 || len(ready) != 0 {
		t.Errorf("got %d technologies and %d readiness entries, want none", len(levels), len(ready))
	}
}

// The game cannot tell an empty array from an empty table, so both shapes have to be
// understood: a decoder that knows only one loses a whole level map without failing.
func TestDecodeLevelsAcceptsBothShapes(t *testing.T) {
	cases := map[string]map[string]levelEntry{
		`[{"name":"health","level":3,"ready":true}]`:     {"health": {Level: 3, Ready: true}},
		`{"1":{"name":"health","level":3,"ready":true}}`: {"health": {Level: 3, Ready: true}},
		`{}`:   nil,
		`[]`:   nil,
		`null`: nil,
		``:     nil,
		`[{"name":"a","level":1,"ready":true},{"name":"a","level":2,"ready":false}]`: {"a": {Level: 2, Ready: false}},
	}

	for raw, want := range cases {
		got, err := decodeLevels([]byte(raw))
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if len(got) != len(want) {
			t.Errorf("%q decoded to %v, want %v", raw, got, want)
		}
		for name, entry := range want {
			if got[name] != entry {
				t.Errorf("%q: %s decoded to %+v, want %+v", raw, name, got[name], entry)
			}
		}
	}
}
