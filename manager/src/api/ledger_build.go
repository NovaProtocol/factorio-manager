package api

import "log"

// ledgerRebuildFromHubs writes the ledger's cargo again from the connector hubs, by the same
// rule a fresh ledger is built with: the least count of each item across the two sides.
//
// It exists for a load. An archive carries the ledger it was taken with, and that ledger was
// written from a live state that can have drifted -- measured on a real archive: a space row of
// 470,924 space science pack while the hub holds 50,000. The saves are the truth for the world,
// so the ledger that describes them is rebuilt from them rather than trusted as taken.
func ledgerRebuildFromHubs(planets []string) {
	if registry == nil {
		return
	}
	space, hasSpace := registry.Get("space")
	if !hasSpace {
		return
	}

	rebuilt := 0
	for _, planet := range planets {
		planetNode, known := registry.Get(planet)
		if !known || planetNode.Kind != "planet" {
			continue
		}
		planetHeld, planetOK := readHubCargo(planetNode, planet)
		spaceHeld, spaceOK := readHubCargo(space, planet)
		if !planetOK || !spaceOK {
			ledgerLogf("ERROR: could not read %s for the rebuild. Action: its ledger rows left as taken", planet)
			continue
		}

		ledgerBuildCargoFromLeast(planet, itemsOf(planetHeld), itemsOf(spaceHeld))
		rebuilt++
	}
	if rebuilt > 0 {
		log.Printf("load: ledger rebuilt from %d hub(s)", rebuilt)
	}
}

// itemsOf turns a held map back into the list the build takes.
func itemsOf(held map[string]int64) platformItemList {
	out := platformItemList{}
	for key, count := range held {
		item, quality, _ := splitItemKey(key)
		out = append(out, platformItem{Item: item, Quality: quality, Count: count})
	}
	return out
}

// splitItemKey undoes the item\x00quality key used by the held maps.
func splitItemKey(key string) (string, string, bool) {
	for i := 0; i < len(key); i++ {
		if key[i] == 0 {
			return key[:i], key[i+1:], true
		}
	}
	return key, "normal", false
}
