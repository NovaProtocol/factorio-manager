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

func copyRequest(entry platformRequest, count int64) platformRequest {
	out := entry
	out.Count = count
	return out
}

// The migration's excess: an old hand-made hub request above the derived truth becomes
// Buffer, once. It never runs twice for a planet.
func migrationBuffer(read syncRead) platformRequestList {
	var out platformRequestList
	excess := func(list, truth platformRequestList) {
		truthCounts := map[string]int64{}
		for _, entry := range truth {
			truthCounts[entry.Item+"|"+entry.Quality] = entry.Count
		}
		for _, entry := range list {
			if extra := entry.Count - truthCounts[entry.Item+"|"+entry.Quality]; extra > 0 {
				out = append(out, copyRequest(entry, extra))
			}
		}
	}
	if read.PlanetGroups != nil {
		excess(read.PlanetGroups.Incoming, read.Incoming)
		excess(read.PlanetGroups.Outgoing, read.Outgoing)
	}
	if read.SpaceGroups != nil {
		excess(read.SpaceGroups.Incoming, read.Incoming)
		excess(read.SpaceGroups.Outgoing, read.Outgoing)
	}

	// Never migrate an item that is already a live canonical request. Doing so put the
	// same item in Buffer and Incoming, which is a request loop, not a useful archive.
	live := map[string]bool{}
	for _, entry := range read.Incoming {
		live[entry.Item+"|"+entry.Quality] = true
	}
	for _, entry := range read.Outgoing {
		live[entry.Item+"|"+entry.Quality] = true
	}
	kept := out[:0]
	for _, entry := range out {
		if !live[entry.Item+"|"+entry.Quality] {
			kept = append(kept, entry)
		}
	}
	return kept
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

		buffer := read.SpaceGroups.Buffer
		if len(buffer) == 0 {
			buffer = read.PlanetGroups.Buffer
		} else if len(read.PlanetGroups.Buffer) > 0 && !sameRequestList(buffer, read.PlanetGroups.Buffer) {
			conflicts = append(conflicts, read.Planet+": buffer differs on both sides; space wins")
		}

		mark := false
		if !migrated[read.Planet] && len(read.PlanetGroups.Buffer) == 0 && len(read.SpaceGroups.Buffer) == 0 {
			if migratedBuffer := migrationBuffer(read); len(migratedBuffer) > 0 {
				buffer = migratedBuffer
				mark = true
			}
		}

		planetLists := map[string]any{}
		if !sameRequestList(read.PlanetGroups.Outgoing, outgoing) {
			planetLists["outgoing"] = sendList(outgoing)
		}
		if !sameRequestList(read.PlanetGroups.Buffer, buffer) {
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
		if !sameRequestList(read.SpaceGroups.Buffer, buffer) {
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

func runStartupSync(scopePlanet string, fix bool, only string) syncReport {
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
	var wg sync.WaitGroup

	for _, planet := range planets {
		node, known := registry.Get(planet)
		if !known {
			continue
		}
		wg.Add(1)
		go func(planet string, node nodes.Node) {
			defer wg.Done()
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
			storeMu.Lock()
			store[planet] = read
			storeMu.Unlock()
		}(planet, node)
	}

	if hasSpace {
		wg.Add(1)
		go func() {
			defer wg.Done()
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
			}
		}()
	}
	wg.Wait()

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
