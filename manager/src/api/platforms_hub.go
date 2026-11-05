package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// The hub board is the planet-side view of a connector: what is in the hub, what the
// requests ask for, and which group asks. It is the same live read the removed Go page
// used, now served as JSON so the React page renders it like every other page.

type hubRow struct {
	Item      string `json:"item"`
	Quality   string `json:"quality"`
	Count     int    `json:"count"`
	Requested int    `json:"requested"`
	Incoming  bool   `json:"incoming"`
	Outgoing  bool   `json:"outgoing"`
	Buffer    bool   `json:"buffer"`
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

func planetsForHub() []string {
	out := []string{}
	for _, node := range registry.Hosted() {
		if node.Kind == "planet" || node.ID == "nauvis" {
			out = append(out, node.ID)
		}
	}
	sort.Strings(out)
	return out
}

// PlatformsHubHandler is one planet's hub board.
func PlatformsHubHandler(w http.ResponseWriter, r *http.Request) {
	space, known := spaceInstance()
	if !known {
		fail(w, http.StatusConflict, "no space server in the fleet")
		return
	}

	planets := planetsForHub()
	selected := strings.TrimSpace(r.URL.Query().Get("planet"))
	found := false
	for _, planet := range planets {
		if planet == selected {
			found = true
			break
		}
	}
	if !found {
		if len(planets) == 0 {
			planets = []string{"nauvis"}
		}
		selected = planets[0]
	}

	rows := collectHub(space, selected)
	totalCount, totalRequested, over := 0, 0, 0
	for _, row := range rows {
		totalCount += row.Count
		totalRequested += row.Requested
		if row.Requested > 0 && row.Count > row.Requested {
			over++
		}
	}

	WriteResponse(w, map[string]any{
		"planets":  planets,
		"selected": selected,
		"rows":     rows,
		"totals": map[string]int{
			"items":     len(rows),
			"in_hub":    totalCount,
			"requested": totalRequested,
			"over":      over,
		},
	})
}
