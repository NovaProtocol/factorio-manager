package api

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// The cargo mirror: the two connector hubs of a planet are compared five items at a time,
// once a second, and the side that is short is set to the higher count. Requests are never
// touched — connector_set_item writes inventory only.
//
// This replaces the absolute resync. It never rewrites a whole hub, so it cannot reset the
// stock the game reads when deciding whether to launch another rocket.

const cargoPageSize = 5

type cargoItem struct {
	Item    string `json:"item"`
	Quality string `json:"quality"`
	Count   int    `json:"count"`
}

type cargoPageReply struct {
	OK    bool        `json:"ok"`
	Total int         `json:"total"`
	Items []cargoItem `json:"items"`
}

var (
	cargoOffsetMu sync.Mutex
	cargoOffsets  = map[string]int{}
)

func startCargoMirror() {
	safego.Go("the cargo mirror", func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			mirrorCargoOnce()
		}
	})
}

func readCargoPage(node nodes.Node, planet string, offset int) (cargoPageReply, error) {
	raw, err := callMod(node, "connector_cargo_page", map[string]any{
		"planet": planet,
		"offset": offset,
		"limit":  cargoPageSize,
	})
	if err != nil {
		return cargoPageReply{}, err
	}
	var reply cargoPageReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return cargoPageReply{}, err
	}
	return reply, nil
}

func cargoCount(items []cargoItem, item, quality string) int {
	for _, entry := range items {
		if entry.Item == item && entry.Quality == quality {
			return entry.Count
		}
	}
	return 0
}

func setHubItem(node nodes.Node, planet, item, quality string, count int) {
	if _, err := callMod(node, "connector_set_item", map[string]any{
		"planet":  planet,
		"item":    item,
		"quality": quality,
		"count":   count,
	}); err != nil {
		log.Printf("cargo mirror: %s %s could not be set to %d: %v", planet, item, count, err)
		return
	}
	log.Printf("cargo mirror: %s %s/%s set to %d on %s", planet, item, quality, count, node.ID)
}

// mirrorCargoOnce walks one page per planet. The offset advances by one page each pass and
// wraps when both sides are exhausted, so a hub of any size is covered in a bounded time.
func mirrorCargoOnce() {
	space, ok := spaceInstance()
	if !ok {
		return
	}
	for _, node := range registry.Hosted() {
		if node.Kind != "planet" {
			continue
		}
		planet := node.ID

		cargoOffsetMu.Lock()
		offset := cargoOffsets[planet]
		cargoOffsetMu.Unlock()
		if offset < 1 {
			offset = 1
		}

		left, leftErr := readCargoPage(node, planet, offset)
		right, rightErr := readCargoPage(space, planet, offset)
		if leftErr != nil || rightErr != nil {
			continue
		}

		seen := map[string]bool{}
		for _, entry := range append(append([]cargoItem{}, left.Items...), right.Items...) {
			key := entry.Item + "|" + entry.Quality
			if seen[key] {
				continue
			}
			seen[key] = true

			haveLeft := cargoCount(left.Items, entry.Item, entry.Quality)
			haveRight := cargoCount(right.Items, entry.Item, entry.Quality)
			want := haveLeft
			if haveRight > want {
				want = haveRight
			}
			if haveLeft < want {
				setHubItem(node, planet, entry.Item, entry.Quality, want)
			}
			if haveRight < want {
				setHubItem(space, planet, entry.Item, entry.Quality, want)
			}
		}

		next := offset + cargoPageSize
		if next > left.Total && next > right.Total {
			next = 1
		}
		cargoOffsetMu.Lock()
		cargoOffsets[planet] = next
		cargoOffsetMu.Unlock()
	}
}
