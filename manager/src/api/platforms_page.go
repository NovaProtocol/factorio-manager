package api

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"sort"
	"strings"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// /platforms shows one tab per planet, and for the selected planet every item either hub
// knows about: how much is in the hub, what the requests ask for, and which group asks.
// Read-only; the same calls the mirror uses.

type hubRow struct {
	Item      string
	Quality   string
	Count     int
	Requested int
	Incoming  bool
	Outgoing  bool
	Buffer    bool
}

func qualityOf(value any) string {
	if value == nil {
		return "normal"
	}
	if text, ok := value.(string); ok {
		return text
	}
	if object, ok := value.(map[string]any); ok {
		if name, ok := object["name"].(string); ok {
			return name
		}
	}
	return "normal"
}

func countOf(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	case json.Number:
		n, _ := typed.Int64()
		return int(n)
	}
	return 0
}

func collectHub(space nodes.Node, planet string) []hubRow {
	rows := map[string]*hubRow{}
	get := func(item, quality string) *hubRow {
		key := item + "|" + quality
		row := rows[key]
		if row == nil {
			row = &hubRow{Item: item, Quality: quality}
			rows[key] = row
		}
		return row
	}
	if raw, err := callMod(space, "sync_read_cargo", planet); err == nil {
		var doc struct {
			Cargo []map[string]any `json:"cargo"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			for _, entry := range doc.Cargo {
				item, _ := entry["item"].(string)
				if item == "" {
					continue
				}
				row := get(item, qualityOf(entry["quality"]))
				row.Count += countOf(entry["count"])
			}
		}
	}
	if raw, err := callMod(space, "sync_read_groups", planet); err == nil {
		// The mod sends an array for a group with rows and an empty object for one without,
		// so each group is decoded on its own rather than as a typed field.
		var doc struct {
			Incoming json.RawMessage `json:"incoming"`
			Outgoing json.RawMessage `json:"outgoing"`
			Buffer   json.RawMessage `json:"buffer"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			parse := func(blob json.RawMessage) []map[string]any {
				var list []map[string]any
				if len(blob) > 0 {
					_ = json.Unmarshal(blob, &list)
				}
				return list
			}
			for _, group := range []struct {
				list []map[string]any
				mark string
			}{{parse(doc.Incoming), "in"}, {parse(doc.Outgoing), "out"}, {parse(doc.Buffer), "buf"}} {
				for _, filter := range group.list {
					value, _ := filter["value"].(map[string]any)
					item, _ := filter["item"].(string)
					quality := qualityOf(filter["quality"])
					if item == "" && value != nil {
						item, _ = value["name"].(string)
						quality = qualityOf(value["quality"])
					}
					if item == "" {
						continue
					}
					row := get(item, quality)
					amount := countOf(filter["count"])
					if amount == 0 {
						amount = countOf(filter["min"])
					}
					row.Requested += amount
					switch group.mark {
					case "in":
						row.Incoming = true
					case "out":
						row.Outgoing = true
					case "buf":
						row.Buffer = true
					}
				}
			}
		}
	}
	out := make([]hubRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Item != out[j].Item {
			return out[i].Item < out[j].Item
		}
		return out[i].Quality < out[j].Quality
	})
	return out
}

func PlatformsPage(w http.ResponseWriter, r *http.Request) {
	space, known := spaceInstance()
	if !known {
		http.Error(w, "no space server in the fleet", http.StatusServiceUnavailable)
		return
	}
	planets := []string{"nauvis", "vulcanus", "fulgora", "gleba", "aquilo"}
	selected := r.URL.Query().Get("planet")
	found := false
	for _, planet := range planets {
		if planet == selected {
			found = true
		}
	}
	if !found {
		selected = planets[0]
	}

	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8"><title>Platforms</title>`)
	b.WriteString(`<style>body{background:#1b1b1b;color:#e8e8e8;font-family:system-ui,sans-serif;margin:0;padding:24px}`)
	b.WriteString(`a{color:#ffb347;text-decoration:none}h1{font-size:20px;margin:0 0 16px}`)
	b.WriteString(`.tabs{display:flex;gap:4px;margin-bottom:16px}.tab{padding:8px 16px;background:#2a2a2a;border-radius:4px 4px 0 0}`)
	b.WriteString(`.tab.on{background:#ffb347;color:#111;font-weight:600}`)
	b.WriteString(`table{border-collapse:collapse;width:100%;font-size:14px}th,td{padding:6px 10px;border-bottom:1px solid #333;text-align:left}`)
	b.WriteString(`th{color:#9a9a9a;font-weight:500}td.n{text-align:right;font-variant-numeric:tabular-nums}`)
	b.WriteString(`.over{color:#ff6b6b}.mark{color:#7fd67f;font-size:12px}</style></head><body>`)
	b.WriteString(`<h1>Platforms</h1><div class="tabs">`)
	for _, planet := range planets {
		class := "tab"
		if planet == selected {
			class = "tab on"
		}
		fmt.Fprintf(&b, `<a class="%s" href="/platforms?planet=%s">%s</a>`, class, planet, planet)
	}
	b.WriteString(`</div>`)

	rows := collectHub(space, selected)
	totalCount, totalRequested, over := 0, 0, 0
	for _, row := range rows {
		totalCount += row.Count
		totalRequested += row.Requested
		if row.Requested > 0 && row.Count > row.Requested {
			over++
		}
	}
	fmt.Fprintf(&b, `<p>%d item types · %d in hub · %d requested · %d over the request</p>`,
		len(rows), totalCount, totalRequested, over)
	b.WriteString(`<table><tr><th>item</th><th>quality</th><th>group</th><th style="text-align:right">in hub</th><th style="text-align:right">requested</th></tr>`)
	for _, row := range rows {
		marks := []string{}
		if row.Incoming {
			marks = append(marks, "in")
		}
		if row.Outgoing {
			marks = append(marks, "out")
		}
		if row.Buffer {
			marks = append(marks, "buf")
		}
		class := ""
		if row.Requested > 0 && row.Count > row.Requested {
			class = ` class="over"`
		}
		fmt.Fprintf(&b, `<tr%s><td>%s</td><td>%s</td><td class="mark">%s</td><td class="n">%d</td><td class="n">%d</td></tr>`,
			class, html.EscapeString(row.Item), html.EscapeString(row.Quality),
			strings.Join(marks, "/"), row.Count, row.Requested)
	}
	b.WriteString(`</table></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}
