package api

import (
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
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

// queueRequestRecalc runs the manager's source -> derived sync after a real platform's
// requests change. The mod's demand loop normally does this itself; when its event is lost
// or its write is refused, this is the repair that still recalculates every planet's
// incoming/outgoing groups instead of leaving the edit only on the space side.
func queueRequestRecalc(reason string) {
	requestRecalcMu.Lock()
	if time.Since(requestRecalcAt) < 5*time.Second {
		requestRecalcMu.Unlock()
		return
	}
	requestRecalcAt = time.Now()
	requestRecalcMu.Unlock()

	safego.Go("request recalc", func() {
		log.Printf("platform requests: recalculating from sources (%s)", reason)
		syncRequestGroups(reason)
	})
}

var requestSyncMu sync.Mutex

// syncRequestGroups recalculates only the request groups, from the real sources.
//
// The full startup reconcile also copies cargo and layouts, and on a busy hub that is both
// slow and the wrong tool for a request edit. A platform request belongs to the space side's
// Outgoing group; a pad request belongs to the planet's Incoming group. Read each source,
// write the derived list to the other side, and leave cargo and layout alone.
func syncRequestGroups(reason string) {
	requestSyncMu.Lock()
	defer requestSyncMu.Unlock()

	space, known := spaceInstance()
	if !known {
		return
	}

	written := 0
	spaceSources, err := syncReadSources(space)
	if err != nil {
		log.Printf("platform requests: space sources failed (%s): %v", reason, err)
	} else {
		for planet, list := range spaceSources.Derived {
			node, ok := registry.Get(planet)
			if !ok || node.Kind != "planet" {
				continue
			}
			if _, err := syncApplyGroups(node, planet, map[string]any{"outgoing": sendList(list)}); err != nil {
				log.Printf("platform requests: %s outgoing failed: %v", planet, err)
				continue
			}
			written++
		}
	}

	for _, node := range registry.Hosted() {
		if node.Kind != "planet" {
			continue
		}
		sources, err := syncReadSources(node)
		if err != nil {
			log.Printf("platform requests: %s sources failed: %v", node.ID, err)
			continue
		}
		list, ok := sources.Derived[node.ID]
		if !ok {
			continue
		}
		if _, err := syncApplyGroups(space, node.ID, map[string]any{"incoming": sendList(list)}); err != nil {
			log.Printf("platform requests: %s incoming failed: %v", node.ID, err)
			continue
		}
		written++
	}
	log.Printf("platform requests: recalculated %d group(s) (%s)", written, reason)
}

var (
	requestRecalcMu sync.Mutex
	requestRecalcAt time.Time
)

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
	// applies by name + ordinal because a name is not unique. Read it live from the space
	// server: the UDP store is empty when one oversized platform dump is refused by the
	// socket, and a request edit then found no ordinal and silently did nothing.
	live, err := livePlatforms(space)
	if err != nil {
		log.Printf("[space]: request copies could not list platforms: %v", err)
		return
	}
	group := groupPlatforms(live)[name]
	ordinal := 0
	for i, platform := range group {
		if platform.Index == index {
			ordinal = i + 1
			if bays == nil {
				bays = platform.Bays
			}
			break
		}
	}
	if ordinal == 0 {
		log.Printf("[space]: requests for %s index %d have no real platform", name, index)
		return
	}

	wroteCopy := false
	for _, node := range registry.Hosted() {
		// Only a planet holds copies. A custom instance is its own world and has no
		// platform with this name; skip it without an error. Some connector builds no
		// longer keep real-platform copies at all -- the connector hub is the planet copy --
		// so a missing copy is a normal state, not a failed request.
		if node.ID == space.ID || node.Kind != "planet" {
			continue
		}
		if _, ok := copyIndexFor(node, name, ordinal); !ok {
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
		wroteCopy = true
		log.Printf("[%s]: requests for %s: %s", node.ID, name, strings.TrimSpace(string(answer)))
	}

	// The same event is the natural moment to make the copy's cargo match the real hub:
	// the platform is about to launch for these requests, and a landing pad can only be
	// served from what the copy actually holds. The full resync does this too, but it
	// reads every platform on every server and took over ten minutes here.
	if wroteCopy {
		syncPlatformCargo(space, name, index, ordinal, bays)
	}
}

// dumpPlatform reads one platform's full hub, one page at a time.
func dumpPlatform(node nodes.Node, index uint32) (platformDump, error) {
	var all platformDump
	cursor := 0
	for pages := 0; pages < 2000; pages++ {
		raw, err := callMod(node, "platform_hub_dump", index, cursor, 200)
		if err != nil {
			return all, err
		}
		var page platformDump
		if err := json.NewDecoder(strings.NewReader(string(raw))).Decode(&page); err != nil {
			return all, err
		}
		if !page.OK && page.Error != "" {
			return all, fmt.Errorf("%s", page.Error)
		}
		all.Instance = page.Instance
		all.Platform = page.Platform
		all.Cargo = append(all.Cargo, page.Cargo...)
		all.Requests = page.Requests
		if page.Done || page.Next <= cursor {
			break
		}
		cursor = page.Next
	}
	return all, nil
}

// copyIndexFor finds the copy's local index by the same name/ordinal pairing the copy
// builder uses, live from that server. The store can lag or hold an empty name; reading the
// server is the only way to know what it actually has.
func copyIndexFor(node nodes.Node, name string, ordinal int) (uint32, bool) {
	list, err := livePlatforms(node)
	if err != nil {
		log.Printf("[%s]: cargo sweep could not list platforms: %v", node.ID, err)
		return 0, false
	}
	group := groupPlatforms(list)[name]
	if ordinal < 1 || ordinal > len(group) {
		log.Printf("[%s]: no copy of %s at ordinal %d", node.ID, name, ordinal)
		return 0, false
	}
	return group[ordinal-1].Index, true
}

var (
	cargoSyncMu sync.Mutex
	cargoSyncAt = map[string]time.Time{}

	// Round-robin position for the background sweep.
	cargoSweepNext int64
)

// startCargoSweep walks one platform every ten seconds. The hub-dump trigger only fires when
// the real cargo changes; a platform the player has not touched never converges, and a copy
// created with a starter pack keeps those items for ever. This closes that gap.
func startCargoSweep() {
	log.Printf("cargo sweep: starting, one platform every 10s")
	safego.Go("cargo sweep", func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			ref, ok := nextPlatformRef()
			if !ok {
				continue
			}
			log.Printf("cargo sweep: next %s ordinal %d index %d", ref.name, ref.ordinal, ref.index)
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer func() {
					if bad := recover(); bad != nil {
						log.Printf("cargo sweep: panic on %s: %v", ref.name, bad)
					}
				}()
				syncPlatformCargo(ref.space, ref.name, ref.index, ref.ordinal, ref.bays)
			}()
			select {
			case <-done:
			case <-time.After(90 * time.Second):
				// One wedged node call must not stop the cycle for ever; this was why the
				// sweep stopped after z_long_haul_1 and every later platform stayed stale.
				log.Printf("cargo sweep: %s did not finish in 90s; moving on", ref.name)
			}
			checkPlatformWeights()
		}
	})
}

var (
	weightCheckMu  sync.Mutex
	weightLoggedAt = map[string]time.Time{}
)

// checkPlatformWeights compares the scalar every server reports in its periodic meta: the
// space server is the truth, each copy reports its own. A mismatch is logged once a minute
// per platform and planet; the item sync is what repairs it.
func checkPlatformWeights() {
	space, known := spaceInstance()
	if !known {
		return
	}
	type entry struct {
		meta *platformMeta
	}
	platformState.mu.RLock()
	reals := groupStore(platformState.instances[space.ID])
	copies := map[string]map[string][]*platformCopy{}
	for _, node := range registry.Hosted() {
		if node.ID == space.ID || node.Kind != "planet" {
			continue
		}
		copies[node.ID] = groupStore(platformState.instances[node.ID])
	}
	platformState.mu.RUnlock()

	weightCheckMu.Lock()
	defer weightCheckMu.Unlock()
	now := time.Now()
	for name, realsForName := range reals {
		for ordinal, real := range realsForName {
			if real.Meta.Weight == nil {
				continue
			}
			for instance, groups := range copies {
				group := groups[name]
				if ordinal >= len(group) {
					continue
				}
				copy := group[ordinal]
				if copy.Meta.Weight == nil || *copy.Meta.Weight == *real.Meta.Weight {
					continue
				}
				key := instance + "|" + name + "|" + fmt.Sprint(real.Meta.Index)
				if now.Sub(weightLoggedAt[key]) < time.Minute {
					continue
				}
				weightLoggedAt[key] = now
				log.Printf("[%s]: weight mismatch %s: real=%.1f copy=%.1f", instance, name,
					*real.Meta.Weight, *copy.Meta.Weight)
			}
		}
	}
}

// groupStore groups a store's platforms by name, ordered by index, the same pairing the
// copy builder uses.
func groupStore(copies map[string]*platformCopy) map[string][]*platformCopy {
	out := map[string][]*platformCopy{}
	for _, copy := range copies {
		out[copy.Meta.Name] = append(out[copy.Meta.Name], copy)
	}
	for name := range out {
		sort.Slice(out[name], func(i, j int) bool {
			return out[name][i].Meta.Index < out[name][j].Meta.Index
		})
	}
	return out
}

type platformRef struct {
	space   nodes.Node
	name    string
	ordinal int
	index   uint32
	bays    *int
}

func nextPlatformRef() (platformRef, bool) {
	space, known := spaceInstance()
	if !known {
		return platformRef{}, false
	}
	real, err := livePlatforms(space)
	if err != nil {
		log.Printf("[space]: cargo sweep could not list platforms: %v", err)
		return platformRef{}, false
	}
	groups := groupPlatforms(real)
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	sort.Strings(names)

	all := make([]platformRef, 0, len(real))
	for _, name := range names {
		for ordinal, p := range groups[name] {
			all = append(all, platformRef{
				space: space, name: name, ordinal: ordinal + 1, index: p.Index, bays: p.Bays,
			})
		}
	}
	if len(all) == 0 {
		return platformRef{}, false
	}
	return all[int(atomic.AddInt64(&cargoSweepNext, 1)-1)%len(all)], true
}

func syncNextPlatformCargo() {
	space, known := spaceInstance()
	if !known {
		return
	}

	// Live from the space server, not the manager's store. A store entry can carry an
	// empty name or a stale index, and ordinalAndBays then returned 0 and the platform was
	// skipped without a word -- eleven of eighteen never synced.
	real, err := livePlatforms(space)
	if err != nil {
		log.Printf("[space]: cargo sweep could not list platforms: %v", err)
		return
	}
	groups := groupPlatforms(real)
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	sort.Strings(names)

	// Flatten name/ordinal pairs into one round-robin list.
	type ref struct {
		name    string
		ordinal int
		index   uint32
		bays    *int
	}
	all := make([]ref, 0, len(real))
	for _, name := range names {
		for ordinal, p := range groups[name] {
			all = append(all, ref{name: name, ordinal: ordinal + 1, index: p.Index, bays: p.Bays})
		}
	}
	if len(all) == 0 {
		return
	}
	entry := all[int(atomic.AddInt64(&cargoSweepNext, 1)-1)%len(all)]
	log.Printf("cargo sweep: %d platform(s), next %s ordinal %d index %d",
		len(all), entry.name, entry.ordinal, entry.index)
	syncPlatformCargo(space, entry.name, entry.index, entry.ordinal, entry.bays)
}

// livePlatform is the shape of the `platforms` call. It is not platformMeta: that one's
// `hub` is the meta stream's unit number (uint32), while this call reports a boolean. Using
// platformMeta here failed every decode with "cannot unmarshal bool into Go struct field
// .platforms.hub of type uint32", which kept the sweep dead.
type livePlatform struct {
	Index uint32 `json:"index"`
	Name  string `json:"name"`
	Bays  *int   `json:"bays"`
}

func livePlatforms(node nodes.Node) ([]livePlatform, error) {
	raw, err := callMod(node, "platforms")
	if err != nil {
		return nil, err
	}
	var answer struct {
		Platforms []livePlatform `json:"platforms"`
	}
	if err := json.NewDecoder(strings.NewReader(string(raw))).Decode(&answer); err != nil {
		return nil, err
	}
	return answer.Platforms, nil
}

// groupPlatforms keeps the name+ordinal order the copy builder pairs on.
func groupPlatforms(list []livePlatform) map[string][]livePlatform {
	out := map[string][]livePlatform{}
	for _, p := range list {
		out[p.Name] = append(out[p.Name], p)
	}
	for name := range out {
		sort.Slice(out[name], func(i, j int) bool { return out[name][i].Index < out[name][j].Index })
	}
	return out
}

// queueCargoSync makes at most one sync per platform per ten seconds. A busy hub changes
// weight constantly (pods, building), and every change must not turn into six RCON calls.
func queueCargoSync(name string, index uint32) {
	key := fmt.Sprintf("%s|%d", name, index)
	cargoSyncMu.Lock()
	if time.Since(cargoSyncAt[key]) < 10*time.Second {
		cargoSyncMu.Unlock()
		return
	}
	cargoSyncAt[key] = time.Now()
	cargoSyncMu.Unlock()

	safego.Go("cargo sync", func() {
		space, known := spaceInstance()
		if !known {
			return
		}
		ordinal, bays := ordinalAndBays(space.ID, name, index)
		if ordinal == 0 {
			return
		}
		syncPlatformCargo(space, name, index, ordinal, bays)
	})
}

// ordinalAndBays finds the real platform's position among platforms of the same name and
// the bay count the manager has for it.
func ordinalAndBays(instance, name string, index uint32) (int, *int) {
	platformState.mu.RLock()
	defer platformState.mu.RUnlock()
	group := make([]*platformCopy, 0, 4)
	for _, copy := range platformState.instances[instance] {
		if copy.Meta.Name == name {
			group = append(group, copy)
		}
	}
	sort.Slice(group, func(i, j int) bool { return group[i].Meta.Index < group[j].Meta.Index })
	for i, copy := range group {
		if copy.Meta.Index == index {
			return i + 1, copy.Meta.Bays
		}
	}
	return 0, nil
}

// modRefusal describes why a mod call did nothing. The mod answers {ok=false, skipped=...}
// or {ok=false, error=...}; callMod only reports transport errors, so a refusal used to look
// exactly like success.
func modRefusal(answer json.RawMessage) string {
	var reply struct {
		// A successful apply_requests / apply_cargo_delta answers {instance, platform, ...}
		// with no `ok` at all; only a refusal sets it to false.
		OK      *bool  `json:"ok"`
		Skipped string `json:"skipped"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(strings.NewReader(string(answer))).Decode(&reply); err != nil {
		return ""
	}
	if reply.Skipped != "" {
		return reply.Skipped
	}
	if reply.Error != "" {
		return reply.Error
	}
	if reply.OK != nil && !*reply.OK {
		return "not ok (no reason given)"
	}
	return ""
}

// syncPlatformCargo makes every copy's hub hold exactly what the real one holds.
func syncPlatformCargo(space nodes.Node, name string, index uint32, ordinal int, bays *int) {
	real, err := dumpPlatform(space, index)
	if err != nil {
		log.Printf("[space]: cargo read for %s failed: %v", name, err)
		return
	}

	// Each planet is a different server with its own RCON connection, so they sync in
	// parallel. Sequentially a platform took ~38 seconds and a full cycle eleven minutes;
	// the verification caught copies mid-cycle.
	var wg sync.WaitGroup
	for _, node := range registry.Hosted() {
		if node.ID == space.ID || node.Kind != "planet" {
			continue
		}
		wg.Add(1)
		go func(node nodes.Node) {
			defer wg.Done()
			defer func() {
				if bad := recover(); bad != nil {
					log.Printf("[%s]: cargo sync for %s panicked: %v", node.ID, name, bad)
				}
			}()

			copyIndex, ok := copyIndexFor(node, name, ordinal)
			if !ok {
				return
			}

			if real.Requests != nil {
				payload := map[string]any{
					"platform": name,
					"ordinal":  ordinal,
					"requests": real.Requests,
				}
				if bays != nil {
					payload["bays"] = *bays
				}
				answer, err := callMod(node, "apply_requests", payload)
				if err != nil {
					log.Printf("[%s]: requests for %s failed: %v", node.ID, name, err)
				} else if refusal := modRefusal(answer); refusal != "" {
					log.Printf("[%s]: requests for %s refused: %s", node.ID, name, refusal)
				}
			}

			copyDump, err := dumpPlatform(node, copyIndex)
			if err != nil {
				log.Printf("[%s]: cargo read for the copy of %s failed: %v", node.ID, name, err)
				return
			}
			// Weight first: it is the scalar both hubs report. Equal weight and equal items
			// means nothing to do; a weight difference with no item difference is logged
			// because it means the two inventories differ in a way the item keys missed.
			if real.Weight != nil && copyDump.Weight != nil && *real.Weight != *copyDump.Weight {
				log.Printf("[%s]: weight for %s real=%.3f copy=%.3f", node.ID, name, *real.Weight, *copyDump.Weight)
			}
			ops := diffItems([]platformItem(real.Cargo), []platformItem(copyDump.Cargo))
			if len(ops) == 0 {
				return
			}
			payload := map[string]any{"platform": name, "ordinal": ordinal, "ops": ops}
			if bays != nil {
				payload["bays"] = *bays
			}
			answer, err := callMod(node, "apply_cargo_delta", payload)
			if err != nil {
				log.Printf("[%s]: cargo for %s failed: %v", node.ID, name, err)
				return
			}
			if refusal := modRefusal(answer); refusal != "" {
				log.Printf("[%s]: cargo for %s refused: %s", node.ID, name, refusal)
				return
			}
			log.Printf("[%s]: cargo for %s: %s", node.ID, name, strings.TrimSpace(string(answer)))
		}(node)
	}
	wg.Wait()
}
