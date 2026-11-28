package api

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// Startup sync: read the truth from every server, plan the writes as a pure function, then
// execute and verify. Incoming is owned by the planet side, Outgoing by the space side,
// Buffer by clock (tie to space). Cargo and layout use the pre-sync's planet-wins rule.

type syncRead struct {
	Planet        string
	Incoming      platformRequestList
	Outgoing      platformRequestList
	PlanetGroups  *syncGroupsReply
	SpaceGroups   *syncGroupsReply
	PlanetCargo   *syncCargoReply
	SpaceCargo    *syncCargoReply
	PlanetLayout  *syncLayoutReply
	SpaceLayout   *syncLayoutReply
	Failed        bool
	FailureReason string
}

type syncAction struct {
	Server   string
	Planet   string
	Groups   map[string]any
	Cargo    platformItemList
	CargoSet bool
	Bays     *int
	Layout   *string
	Reason   string
}

type syncReport struct {
	Planets   int
	Actions   int
	Written   int
	Failed    int
	Conflicts []string
	Failures  []string
	Details   []string
	LastAt    time.Time
}

func (action syncAction) kind() string {
	switch {
	case action.Groups != nil:
		return "groups"
	case action.CargoSet:
		return "cargo"
	default:
		return "layout"
	}
}

var (
	lastSyncMu     sync.Mutex
	lastSyncReport = syncReport{}
)

func sameItems(a, b platformItemList) bool {
	// A hub dump is a list of stacks, not a list of item types: the same item can appear
	// many times. Comparing one stack's count made a full hub look permanently different and
	// planned the same cargo correction on every sweep.
	counts := map[string]int64{}
	for _, entry := range a {
		counts[entry.Item+"|"+entry.Quality] += entry.Count
	}
	for _, entry := range b {
		counts[entry.Item+"|"+entry.Quality] -= entry.Count
	}
	for _, remaining := range counts {
		if remaining != 0 {
			return false
		}
	}
	return true
}

func normalizeItems(list platformItemList) platformItemList {
	type itemMeta struct {
		Quality string
		Count   int64
	}
	counts := map[string]itemMeta{}
	for _, entry := range list {
		if entry.Count <= 0 {
			continue
		}
		key := entry.Item + "|" + entry.Quality
		meta := counts[key]
		meta.Quality = entry.Quality
		meta.Count += entry.Count
		counts[key] = meta
	}
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make(platformItemList, 0, len(keys))
	for _, key := range keys {
		item, _, _ := strings.Cut(key, "|")
		meta := counts[key]
		out = append(out, platformItem{Item: item, Quality: meta.Quality, Count: meta.Count})
	}
	return out
}

// planSync is pure: no servers, no globals except the passed data. It returns the actions
// and the conflicts; every action carries the full list it writes.
func planSync(reads []syncRead, migrated map[string]bool) ([]syncAction, []string) {
	var actions []syncAction
	var conflicts []string

	for _, read := range reads {
		if read.Failed || read.PlanetGroups == nil || read.SpaceGroups == nil {
			continue
		}
		incoming := read.Incoming
		outgoing := read.Outgoing

		// Buffer is retired. It was only ever populated by the old migration, and that
		// migration turned surplus request counts into duplicate Incoming/Outgoing entries:
		// a request loop the game can never satisfy. Clear it on both sides instead of
		// preserving it or creating a new one.
		mark := false
		buffer := platformRequestList{}
		if len(read.PlanetGroups.Buffer) > 0 {
			mark = true
		}
		if len(read.SpaceGroups.Buffer) > 0 {
			mark = true
		}

		planetLists := map[string]any{}
		if !sameRequestList(read.PlanetGroups.Outgoing, outgoing) {
			planetLists["outgoing"] = sendList(outgoing)
		}
		if len(read.PlanetGroups.Buffer) > 0 {
			planetLists["buffer"] = sendList(buffer)
		}
		if mark {
			planetLists["mark_buffer_migrated"] = true
		}
		if len(planetLists) > 0 {
			actions = append(actions, syncAction{
				Server: read.Planet, Planet: read.Planet, Groups: planetLists,
				Reason: "planet hub: " + diffRequests(read.PlanetGroups.Outgoing, outgoing),
			})
		}

		spaceLists := map[string]any{}
		if !sameRequestList(read.SpaceGroups.Incoming, incoming) {
			spaceLists["incoming"] = sendList(incoming)
		}
		if len(read.SpaceGroups.Buffer) > 0 {
			spaceLists["buffer"] = sendList(buffer)
		}
		if mark {
			spaceLists["mark_buffer_migrated"] = true
		}
		if len(spaceLists) > 0 {
			actions = append(actions, syncAction{
				Server: "space", Planet: read.Planet, Groups: spaceLists,
				Reason: "space hub: " + diffRequests(read.SpaceGroups.Incoming, incoming),
			})
		}

		// Cargo: the existing pre-sync rule is the planet side's cargo (preferPlanet).
		if read.PlanetCargo != nil && read.SpaceCargo != nil && !sameItems(read.PlanetCargo.Cargo, read.SpaceCargo.Cargo) {
			actions = append(actions, syncAction{
				Server: "space", Planet: read.Planet, Cargo: normalizeItems(read.PlanetCargo.Cargo), CargoSet: true,
				Reason: "cargo: " + diffCargoItems(read.SpaceCargo.Cargo, read.PlanetCargo.Cargo),
			})
		}
		// Layout: same rule (the planet side's bays/layout is canonical).
		if read.PlanetLayout != nil && read.SpaceLayout != nil && read.PlanetLayout.Layout != read.SpaceLayout.Layout {
			layout := read.PlanetLayout.Layout
			actions = append(actions, syncAction{
				Server: "space", Planet: read.Planet, Bays: read.PlanetLayout.Bays, Layout: &layout,
				Reason: fmt.Sprintf("layout: %d bay(s) from the planet side", len(read.PlanetLayout.Layout)),
			})
		}
	}
	return actions, conflicts
}

func diffRequests(old, new platformRequestList) string {
	before := map[string]int64{}
	for _, entry := range old {
		before[entry.Item+"|"+entry.Quality] = entry.Count
	}
	var parts []string
	for _, entry := range new {
		key := entry.Item + "|" + entry.Quality
		if was := before[key]; was != entry.Count {
			parts = append(parts, fmt.Sprintf("set %s to %d", key, entry.Count))
		}
		delete(before, key)
	}
	for key := range before {
		parts = append(parts, "delete "+key)
	}
	sort.Strings(parts)
	return joinReason(parts)
}

func diffCargoItems(old, new platformItemList) string {
	before := map[string]int64{}
	for _, entry := range old {
		before[entry.Item+"|"+entry.Quality] += entry.Count
	}
	after := map[string]int64{}
	for _, entry := range new {
		after[entry.Item+"|"+entry.Quality] += entry.Count
	}
	var parts []string
	for key, count := range after {
		if was, seen := before[key]; seen && was != count {
			parts = append(parts, fmt.Sprintf("set %s to %d", key, count))
		} else if !seen {
			parts = append(parts, fmt.Sprintf("add %s x%d", key, count))
		}
	}
	for key := range before {
		if _, still := after[key]; !still {
			parts = append(parts, "delete "+key)
		}
	}
	sort.Strings(parts)
	return joinReason(parts)
}

func joinReason(parts []string) string {
	if len(parts) == 0 {
		return "no change"
	}
	out := parts[0]
	for _, part := range parts[1:] {
		out += ", " + part
	}
	return out
}

func executeSyncAction(action syncAction) error {
	node, known := registry.Get(action.Server)
	if !known {
		return fmt.Errorf("no server %s", action.Server)
	}
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		var reply *syncApplyReply
		var err error
		switch {
		case action.Groups != nil:
			reply, err = syncApplyGroups(node, action.Planet, action.Groups)
		case action.CargoSet:
			reply, err = syncApplyCargo(node, action.Planet, action.Cargo)
		default:
			layout := ""
			if action.Layout != nil {
				layout = *action.Layout
			}
			reply, err = syncApplyLayout(node, action.Planet, action.Bays, layout)
		}
		if err == nil && reply != nil && reply.Verified {
			// The hub now holds this, so the ledger's row for that side has to say so.
			// Without this the ledger keeps whatever it last recorded for a space row while
			// the hub is rewritten from the planet's cargo: the two then disagree forever,
			// because only the drift-correction path ever writes a row, and it writes the
			// planet side.
			if action.CargoSet {
				ledgerRecordCargo(action.Server, action.Planet, action.Cargo)
			}
			return nil
		}
		if err != nil {
			last = err
		} else {
			last = fmt.Errorf("not verified")
		}
		time.Sleep(time.Second)
	}
	return last
}

var connectorSyncMu sync.Mutex

func runStartupSync(scopePlanet string, fix bool, only string) syncReport {
	connectorSyncMu.Lock()
	defer connectorSyncMu.Unlock()
	if registry == nil {
		return syncReport{LastAt: time.Now().UTC()}
	}
	hosted := registry.Hosted()
	planets := []string{}
	for _, node := range hosted {
		if node.Kind == "planet" && (scopePlanet == "" || node.ID == scopePlanet) {
			planets = append(planets, node.ID)
		}
	}
	if scopePlanet != "" && len(planets) == 0 {
		if _, known := registry.Get(scopePlanet); known {
			planets = append(planets, scopePlanet)
		}
	}
	sort.Strings(planets)
	space, hasSpace := registry.Get("space")

	migrated := map[string]bool{}
	if hasSpace {
		if info, err := syncInfo(space); err == nil {
			for planet, value := range info.BufferMigrated {
				migrated[planet] = value
			}
		}
	}

	store := map[string]*syncRead{}
	var storeMu sync.Mutex
	var planetWG sync.WaitGroup

	for _, planet := range planets {
		node, known := registry.Get(planet)
		if !known {
			continue
		}
		planetWG.Add(1)
		go func(planet string, node nodes.Node) {
			defer planetWG.Done()
			read := &syncRead{Planet: planet}
			info, err := syncInfo(node)
			if err != nil || info.Protocol != 2 {
				read.Failed = true
				read.FailureReason = "protocol"
			} else {
				sources, err := syncReadSources(node)
				if err != nil || sources.Derived == nil {
					read.Failed = true
					read.FailureReason = "sources"
				} else {
					read.Incoming = sources.Derived[planet]
					read.PlanetGroups, _ = syncReadGroups(node, planet)
					read.PlanetCargo, _ = syncReadCargo(node, planet)
					read.PlanetLayout, _ = syncReadLayout(node, planet)
				}
			}
			if read.PlanetGroups == nil || read.PlanetCargo == nil || read.PlanetLayout == nil {
				read.Failed = true
				if read.FailureReason == "" {
					read.FailureReason = "planet read"
				}
			}
			planetCargo := 0
			if read.PlanetCargo != nil {
				planetCargo = len(read.PlanetCargo.Cargo)
			}
			log.Printf("connector sync diag: %s planet groups=%v cargo=%d hub=%v failed=%v", planet,
				read.PlanetGroups != nil, planetCargo, read.PlanetCargo != nil && read.PlanetCargo.Hub, read.Failed)
			storeMu.Lock()
			store[planet] = read
			storeMu.Unlock()
		}(planet, node)
	}
	// The space read fills fields on the planet records, so the records have to exist
	// first. Starting both halves together let the space loop see nil records and skip
	// every planet, which made the pre-sync report zero actions and silently ignore a
	// cargo mismatch.
	planetWG.Wait()

	if hasSpace {
		var spaceWG sync.WaitGroup
		spaceWG.Add(1)
		go func() {
			defer spaceWG.Done()
			info, err := syncInfo(space)
			if err != nil || info.Protocol != 2 {
				for _, planet := range planets {
					storeMu.Lock()
					read := store[planet]
					if read != nil {
						read.Failed = true
						read.FailureReason = "space protocol"
					}
					storeMu.Unlock()
				}
				return
			}
			sources, err := syncReadSources(space)
			if err != nil || sources.Derived == nil {
				for _, planet := range planets {
					storeMu.Lock()
					if read := store[planet]; read != nil {
						read.Failed = true
						read.FailureReason = "space sources"
					}
					storeMu.Unlock()
				}
				return
			}
			for _, planet := range planets {
				storeMu.Lock()
				read := store[planet]
				storeMu.Unlock()
				if read == nil {
					continue
				}
				read.Outgoing = sources.Derived[planet]
				read.SpaceGroups, _ = syncReadGroups(space, planet)
				read.SpaceCargo, _ = syncReadCargo(space, planet)
				read.SpaceLayout, _ = syncReadLayout(space, planet)
				if read.SpaceGroups == nil || read.SpaceCargo == nil || read.SpaceLayout == nil {
					read.Failed = true
					if read.FailureReason == "" {
						read.FailureReason = "space read"
					}
				}
				spaceCargo := 0
				if read.SpaceCargo != nil {
					spaceCargo = len(read.SpaceCargo.Cargo)
				}
				log.Printf("connector sync diag: %s space groups=%v cargo=%d hub=%v failed=%v", planet,
					read.SpaceGroups != nil, spaceCargo, read.SpaceCargo != nil && read.SpaceCargo.Hub, read.Failed)
			}
		}()
		spaceWG.Wait()
	}

	reads := make([]syncRead, 0, len(planets))
	for _, planet := range planets {
		storeMu.Lock()
		read := store[planet]
		storeMu.Unlock()
		if read != nil {
			reads = append(reads, *read)
		}
	}

	actions, conflicts := planSync(reads, migrated)
	if only != "" {
		filtered := actions[:0]
		for _, action := range actions {
			if action.kind() == only {
				filtered = append(filtered, action)
			}
		}
		actions = filtered
	}
	report := syncReport{Planets: len(reads), Actions: len(actions), Conflicts: conflicts, LastAt: time.Now().UTC()}
	for _, read := range reads {
		if read.Failed {
			report.Failures = append(report.Failures, fmt.Sprintf("%s: %s", read.Planet, read.FailureReason))
		}
	}
	for _, action := range actions {
		report.Details = append(report.Details,
			fmt.Sprintf("%s %s %s: %s", action.Server, action.Planet, action.CallName(), action.Reason))
	}
	if !fix {
		lastSyncMu.Lock()
		lastSyncReport = report
		lastSyncMu.Unlock()
		return report
	}
	for _, action := range actions {
		log.Printf("connector sync: %s %s %s: %s", action.Server, action.Planet, action.CallName(), action.Reason)
		if err := executeSyncAction(action); err != nil {
			report.Failed++
			report.Failures = append(report.Failures, fmt.Sprintf("%s %s: %v", action.Server, action.Planet, err))
			continue
		}
		report.Written++
	}

	// Verify the groups once more for every planet that was written.
	for _, action := range actions {
		if action.Groups == nil {
			continue
		}
		node, known := registry.Get(action.Server)
		if !known {
			continue
		}
		actual, err := syncReadGroups(node, action.Planet)
		if err != nil {
			log.Printf("connector sync: verify %s %s failed: %v", action.Server, action.Planet, err)
			continue
		}
		for name, value := range action.Groups {
			list, ok := value.([]platformRequest)
			if !ok || name == "mark_buffer_migrated" {
				continue
			}
			if !sameRequestList(actualList(actual, name), platformRequestList(list)) {
				log.Printf("connector sync: ERROR %s %s %s does not match after write", action.Server, action.Planet, name)
			}
		}
	}

	lastSyncMu.Lock()
	lastSyncReport = report
	lastSyncMu.Unlock()
	log.Printf("connector sync: %d planet(s), %d action(s), %d written, %d failed, %d conflict(s)",
		report.Planets, report.Actions, report.Written, report.Failed, len(report.Conflicts))
	return report
}

func (action syncAction) CallName() string {
	switch {
	case action.Groups != nil:
		return "sync_apply_groups"
	case action.CargoSet:
		return "sync_apply_cargo"
	default:
		return "sync_apply_layout"
	}
}

func actualList(reply *syncGroupsReply, name string) platformRequestList {
	switch name {
	case "incoming":
		return reply.Incoming
	case "outgoing":
		return reply.Outgoing
	case "buffer":
		return reply.Buffer
	}
	return nil
}

func scopeForInstance(instance string) string {
	if instance == "space" {
		return ""
	}
	return instance
}
