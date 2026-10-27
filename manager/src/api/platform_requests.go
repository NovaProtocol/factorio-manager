package api

import (
	"log"
	"sort"
	"strings"
)

// Applying a real hub's logistic request list to every planet copy.
//
// The mod pushes platform_requests with the list attached the moment a real hub's filters
// change. This is the direct path: find the real platform's ordinal among platforms of the
// same name (the copy builder pairs by name and that order), then write the same list to each
// planet's copy. No fleet-wide resync, so a station's request lands everywhere in one round
// trip instead of minutes.
//
// The old path (a full resync) is still the fallback when the event carries no list, which is
// what an older mod build sends.

func applyRequestsToCopies(source, name string, index uint32, requests []platformRequest, bays *int) {
	space, known := spaceInstance()
	if !known {
		return
	}
	// Only a real hub produces this event; a planet's copy edits are ignored by the mod.
	if source != space.ID {
		return
	}

	// The ordinal of the real platform within its name group, sorted by index. The mod
	// applies by name + ordinal because a name is not unique.
	ordinal := 0
	platformState.mu.RLock()
	group := make([]*platformCopy, 0, 4)
	for _, copy := range platformState.instances[space.ID] {
		if copy.Meta.Name == name {
			group = append(group, copy)
		}
	}
	platformState.mu.RUnlock()
	if len(group) == 0 {
		// The store has not seen it yet; the full resync is the safe answer.
		requestAutoResync(source)
		return
	}
	sort.Slice(group, func(i, j int) bool { return group[i].Meta.Index < group[j].Meta.Index })
	for i, copy := range group {
		if copy.Meta.Index == index {
			ordinal = i + 1
			break
		}
	}
	if ordinal == 0 {
		requestAutoResync(source)
		return
	}

	for _, node := range registry.Hosted() {
		if node.ID == space.ID {
			continue
		}
		payload := map[string]any{
			"platform": name,
			"ordinal":  ordinal,
			"requests": requests,
		}
		if bays != nil {
			payload["bays"] = *bays
		}
		answer, err := callMod(node, "apply_requests", payload)
		if err != nil {
			log.Printf("[%s]: requests for %s failed: %v", node.ID, name, err)
			continue
		}
		log.Printf("[%s]: requests for %s: %s", node.ID, name, strings.TrimSpace(string(answer)))
	}
}
