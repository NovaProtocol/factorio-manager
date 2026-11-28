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
			items += fmt.Sprintf(`{"name":"tech-%03d","level":%d,"ready":true}`, index, index%40)
			count++
		}
		return fmt.Sprintf(`{"items":[%s],"count":%d,"total":%d}`, items, count, total), nil
	}

	levels, err := readResearchLevelPages(call)
	if err != nil {
		t.Fatal(err)
	}

	if len(levels) != total {
		t.Fatalf("assembled %d technologies, want %d", len(levels), total)
	}
	if calls != 3 {
		t.Errorf("made %d calls for %d items in pages of 64, want 3", calls, total)
	}
	if levels["tech-000"] != 0 || levels["tech-149"] != 149%40 {
		t.Errorf("the assembled map lost entries: tech-000=%d tech-149=%d",
			levels["tech-000"], levels["tech-149"])
	}
}

// A count that disagrees with the data must not spin, and an empty tree is a legitimate
// answer rather than an error -- a fresh world has no infinite research yet.
func TestReadResearchLevelsStopsOnAnEmptyPage(t *testing.T) {
	calls := 0

	call := func(string, ...any) (string, error) {
		calls++
		if calls == 1 {
			return `{"items":[{"name":"a","level":2},{"name":"b","level":3}],"count":2,"total":900}`, nil
		}
		return `{"items":{},"count":0,"total":900}`, nil
	}

	levels, err := readResearchLevelPages(call)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("made %d calls, want 2 before the empty page ended it", calls)
	}
	if len(levels) != 2 {
		t.Errorf("kept %d technologies, want 2", len(levels))
	}

	empty := func(string, ...any) (string, error) {
		return `{"items":{},"count":0,"total":0}`, nil
	}
	levels, err = readResearchLevelPages(empty)
	if err != nil {
		t.Fatal(err)
	}
	if len(levels) != 0 {
		t.Errorf("got %d technologies, want none", len(levels))
	}
}

// The game cannot tell an empty array from an empty table, so both shapes have to be
// understood: a decoder that knows only one loses a whole level map without failing.
func TestDecodeLevelsAcceptsBothShapes(t *testing.T) {
	cases := map[string]map[string]int{
		`[{"name":"health","level":3}]`:     {"health": 3},
		`{"1":{"name":"health","level":3}}`: {"health": 3},
		`{}`:                                nil,
		`[]`:                                nil,
		`null`:                              nil,
		``:                                  nil,
		`[{"name":"a","level":1},{"name":"a","level":2}]`: {"a": 2},
	}

	for raw, want := range cases {
		got, err := decodeLevels([]byte(raw))
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if len(got) != len(want) {
			t.Errorf("%q decoded to %v, want %v", raw, got, want)
		}
		for name, level := range want {
			if got[name] != level {
				t.Errorf("%q: %s decoded to %d, want %d", raw, name, got[name], level)
			}
		}
	}
}
