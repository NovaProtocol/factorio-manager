package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// The debug page is deliberately built on the same reads and plan as a fleet start. A
// check must not be able to disagree with the real sync just because it uses a second
// implementation, and a fix must be the action the startup sweep would take.

type debugCheck struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Scope       []string `json:"scope"`
	Description string   `json:"description"`
	Fixable     bool     `json:"fixable"`
}

type debugResult struct {
	Check   string   `json:"check"`
	Fixed   bool     `json:"fixed"`
	Status  string   `json:"status"`
	Summary string   `json:"summary"`
	Details []string `json:"details"`
}

var debugChecks = []debugCheck{
	{ID: "sync", Name: "Full connector sync", Scope: []string{"multi"}, Fixable: true,
		Description: "Read both sides of every connector, plan groups, cargo and bay layouts, then optionally write the plan."},
	{ID: "requests", Name: "Request parity", Scope: []string{"multi"}, Fixable: true,
		Description: "Compare planet-owned incoming and space-owned outgoing requests with the owner's own source data."},
	{ID: "inventory", Name: "Inventory parity", Scope: []string{"multi"}, Fixable: true,
		Description: "Compare the cargo held by each planet connector with its space counterpart."},
	{ID: "layout", Name: "Connector bay layout", Scope: []string{"multi"}, Fixable: true,
		Description: "Compare the cargo-bay shape of each planet connector with its space counterpart."},
	{ID: "loops", Name: "Request loops", Scope: []string{"multi"}, Fixable: false,
		Description: "Report an item requested in both directions between a planet pad and a platform. Check only: deleting user requests is never automatic."},
	{ID: "no-filter", Name: "Unfiltered platform requests", Scope: []string{"multi"}, Fixable: false,
		Description: "Find platform requests with no import planet. Check only: the owner must choose a source."},
	{ID: "health", Name: "Server health", Scope: []string{"both"}, Fixable: false,
		Description: "Check every server is running, identified and on the expected connector version."},
	{ID: "telemetry", Name: "UPS and speed telemetry", Scope: []string{"both"}, Fixable: false,
		Description: "Check that the connector reports UPS, RAM and simulation speed for every running server."},
	{ID: "solo", Name: "Solo connector mode", Scope: []string{"single"}, Fixable: false,
		Description: "Check the solo profile has one World instance, no fleet destinations and the connector installed for telemetry."},
	{ID: "settings", Name: "Runtime settings", Scope: []string{"both"}, Fixable: false,
		Description: "Show the effective pause, autosave and connector-mode settings for this profile."},
}

func DebugChecksHandler(w http.ResponseWriter, r *http.Request) {
	WriteResponse(w, debugChecks)
}

func DebugRunHandler(w http.ResponseWriter, r *http.Request) {
	check := muxVar(r, "check")
	meta, known := debugCheckByID(check)
	if !known {
		fail(w, http.StatusNotFound, "no debug check called %q", check)
		return
	}

	var body struct {
		Fix bool `json:"fix"`
	}
	if r.Body != nil {
		_ = decodeBody(r, &body)
	}
	if body.Fix && !meta.Fixable {
		fail(w, http.StatusBadRequest, "%s is check-only; fixing it would change player requests", meta.Name)
		return
	}

	result := debugResult{Check: check, Fixed: body.Fix, Details: []string{}}
	switch check {
	case "sync", "requests", "layout":
		result = runDebugSync(check, body.Fix)
	case "inventory":
		result = debugCargoParity(body.Fix)
	case "loops":
		result = debugRequestAudit(true)
	case "no-filter":
		result = debugRequestAudit(false)
	case "health", "telemetry", "solo":
		result = debugHealth(check)
	case "settings":
		result = debugSettings()
	}
	WriteResponse(w, result)
}

func debugCheckByID(id string) (debugCheck, bool) {
	for _, check := range debugChecks {
		if check.ID == id {
			return check, true
		}
	}
	return debugCheck{}, false
}

func runDebugSync(check string, fix bool) debugResult {
	if activeProfileIsSingle() {
		return debugResult{Check: check, Fixed: fix, Status: "not-applicable",
			Summary: "Connector platform sync belongs to Multi Server profiles.",
			Details: []string{"This is a Single Server profile."}}
	}

	only := ""
	switch check {
	case "requests":
		only = "groups"
	case "inventory":
		only = "cargo"
	case "layout":
		only = "layout"
	}

	reconcileMu.Lock()
	report := runStartupSync("", fix, only)
	reconcileMu.Unlock()

	status := "ok"
	if len(report.Failures) > 0 || report.Failed > 0 {
		status = "error"
	} else if report.Actions > 0 {
		status = "warn"
	}

	summary := fmt.Sprintf("%d planet(s), %d planned action(s)", report.Planets, report.Actions)
	if fix {
		summary = fmt.Sprintf("%d planet(s), %d planned, %d written, %d failed", report.Planets, report.Actions, report.Written, report.Failed)
	}
	details := append([]string{}, report.Details...)
	details = append(details, report.Failures...)
	details = append(details, report.Conflicts...)
	if len(details) == 0 {
		if status == "ok" {
			details = append(details, "No differences found.")
		} else {
			details = append(details, "No action details returned.")
		}
	}

	return debugResult{Check: check, Fixed: fix, Status: status, Summary: summary, Details: details}
}

// debugRequestAudit reads the same source tables the sync uses. A loop here means the
// same item is requested from a planet by a platform and from space by that planet's pad;
// no-filter means a platform request with no import planet at all.
func debugRequestAudit(loops bool) debugResult {
	result := debugResult{Check: "loops", Status: "ok", Details: []string{}}
	if !loops {
		result.Check = "no-filter"
	}
	if activeProfileIsSingle() || registry == nil {
		result.Status = "not-applicable"
		result.Summary = "Platform request audits belong to Multi Server profiles."
		return result
	}

	padItems := map[string]map[string]bool{}
	padLabels := map[string]string{}
	platformItems := []struct {
		planet     string
		name       string
		key        string
		importFrom string
	}{}

	for _, node := range registry.Hosted() {
		sources, err := syncReadSources(node)
		if err != nil {
			result.Status = "error"
			result.Details = append(result.Details, fmt.Sprintf("%s: %v", node.ID, err))
			continue
		}
		for _, source := range sources.Sources {
			if source.Kind == "pad" {
				planet := source.Planet
				if planet == "" {
					planet = node.ID
				}
				if padItems[planet] == nil {
					padItems[planet] = map[string]bool{}
				}
				for _, entry := range source.Entries {
					key := entry.Item + "|" + entry.Quality
					padItems[planet][key] = true
					padLabels[key] = entry.Item + " (" + entry.Quality + ")"
				}
			}
			if source.Kind == "platform" {
				planet := source.Planet
				for _, entry := range source.Entries {
					platformItems = append(platformItems, struct {
						planet     string
						name       string
						key        string
						importFrom string
					}{
						planet: planet, name: source.Name,
						key:        entry.Item + "|" + entry.Quality,
						importFrom: entry.ImportFrom,
					})
				}
			}
		}
	}

	if loops {
		// The in-game Checks window historically compared only Incoming and Outgoing. Buffer
		// is a third request group and can duplicate either one; include it here too.
		addBuffer := func(planet string, groups *syncGroupsReply) {
			if groups == nil || !groups.Hub {
				return
			}
			incoming := map[string]bool{}
			outgoing := map[string]bool{}
			for _, entry := range groups.Incoming {
				incoming[entry.Item+"|"+entry.Quality] = true
			}
			for _, entry := range groups.Outgoing {
				outgoing[entry.Item+"|"+entry.Quality] = true
			}
			for _, entry := range groups.Buffer {
				key := entry.Item + "|" + entry.Quality
				other := ""
				if incoming[key] {
					other = "incoming"
				} else if outgoing[key] {
					other = "outgoing"
				}
				if other != "" {
					result.Details = append(result.Details,
						fmt.Sprintf("%s: buffer duplicates %s for %s", planet, other, entry.Item+" ("+entry.Quality+")"))
				}
			}
		}
		if space, known := registry.Get("space"); known {
			for _, node := range registry.Hosted() {
				if node.Kind != "planet" {
					continue
				}
				planetGroups, _ := syncReadGroups(node, node.ID)
				addBuffer(node.ID, planetGroups)
				spaceGroups, _ := syncReadGroups(space, node.ID)
				addBuffer(node.ID+" space", spaceGroups)
			}
		}

		found := map[string]bool{}
		for _, item := range platformItems {
			if padItems[item.planet][item.key] {
				label := fmt.Sprintf("%s: %s is requested both from space and from platforms", item.planet, padLabels[item.key])
				if !found[label] {
					found[label] = true
					result.Details = append(result.Details, label)
				}
			}
		}
		if len(result.Details) > 0 {
			result.Status = "warn"
			result.Summary = fmt.Sprintf("%d request loop(s) found", len(result.Details))
		} else {
			result.Summary = "No request loops found."
		}
		return result
	}

	seen := map[string]bool{}
	for _, item := range platformItems {
		source := strings.TrimSpace(item.importFrom)
		if source != "" && !strings.EqualFold(source, "any") && !strings.EqualFold(source, "all") {
			continue
		}
		label := fmt.Sprintf("%s on %s has no import planet", item.name, item.planet)
		if !seen[label] {
			seen[label] = true
			result.Details = append(result.Details, label)
		}
	}
	if len(result.Details) > 0 {
		result.Status = "warn"
		result.Summary = fmt.Sprintf("%d platform request(s) have no filter", len(result.Details))
	} else {
		result.Summary = "Every platform request names an import planet."
	}
	return result
}

// debugCargoParity is the direct inventory check. It reads both hub cargo lists and
// compares per item; the startup plan path is not used because it has been returning a
// false "no differences" for real hub differences.
func debugCargoParity(fix bool) debugResult {
	result := debugResult{Check: "inventory", Fixed: fix, Status: "ok", Details: []string{}}
	failures := []string{}
	written := 0
	space, hasSpace := spaceInstance()
	if registry == nil || !hasSpace {
		result.Status = "error"
		result.Summary = "No space instance."
		return result
	}
	for _, node := range registry.Hosted() {
		if node.Kind != "planet" {
			continue
		}
		left, err := syncReadCargo(node, node.ID)
		if err != nil || left == nil {
			failures = append(failures, fmt.Sprintf("%s planet cargo: %v", node.ID, err))
			continue
		}
		right, err := syncReadCargo(space, node.ID)
		if err != nil || right == nil {
			failures = append(failures, fmt.Sprintf("%s space cargo: %v", node.ID, err))
			continue
		}
		if sameItems(left.Cargo, right.Cargo) {
			continue
		}
		union := cargoUnion(left.Cargo, right.Cargo)
		result.Details = append(result.Details, fmt.Sprintf("%s: cargo differs (planet %d, space %d)", node.ID, len(left.Cargo), len(right.Cargo)))
		if !fix {
			continue
		}
		if _, err := syncApplyCargo(node, node.ID, union); err != nil {
			failures = append(failures, fmt.Sprintf("%s planet cargo apply: %v", node.ID, err))
			continue
		}
		if _, err := syncApplyCargo(space, node.ID, union); err != nil {
			failures = append(failures, fmt.Sprintf("%s space cargo apply: %v", node.ID, err))
			continue
		}
		written++
	}
	if len(failures) > 0 {
		result.Status = "error"
		result.Summary = fmt.Sprintf("%d cargo failure(s)", len(failures))
		result.Details = append(result.Details, failures...)
	} else if len(result.Details) > 0 {
		result.Status = "warn"
		if fix {
			result.Summary = fmt.Sprintf("%d cargo difference(s), %d written", len(result.Details), written)
		} else {
			result.Summary = fmt.Sprintf("%d cargo difference(s)", len(result.Details))
		}
	} else {
		result.Summary = "No differences found."
	}
	return result
}

func cargoUnion(left, right platformItemList) platformItemList {
	// A hub dump is a stack list. Sum each side first, then take the higher total per
	// item. Taking the larger single stack instead collapsed totals to one stack.
	totals := func(list platformItemList) map[string]platformItem {
		out := map[string]platformItem{}
		for _, entry := range list {
			key := entry.Item + "|" + entry.Quality
			item := out[key]
			item.Item = entry.Item
			item.Quality = entry.Quality
			item.Count += entry.Count
			out[key] = item
		}
		return out
	}
	leftTotals, rightTotals := totals(left), totals(right)
	keys := make([]string, 0, len(leftTotals)+len(rightTotals))
	seen := map[string]bool{}
	for key := range leftTotals {
		keys, seen[key] = append(keys, key), true
	}
	for key := range rightTotals {
		if !seen[key] {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	out := make(platformItemList, 0, len(keys))
	for _, key := range keys {
		item := leftTotals[key]
		if rightTotals[key].Count > item.Count {
			item = rightTotals[key]
		}
		out = append(out, item)
	}
	return out
}

func debugHealth(kind string) debugResult {
	status := buildControlStatus()
	result := debugResult{Check: kind, Details: []string{}}
	if status.Profile == nil {
		result.Status = "error"
		result.Summary = "No profile selected."
		return result
	}
	if kind == "solo" && !activeProfileIsSingle() {
		result.Status = "not-applicable"
		result.Summary = "Solo checks belong to Single Server profiles."
		return result
	}

	bad := 0
	for _, server := range status.Servers {
		result.Details = append(result.Details, fmt.Sprintf("%s: %s (running=%t, expected=%s)",
			server.Name, server.State, server.Running, server.Expected))
		if !server.Running || server.State == "crashed" || server.State == "starting" {
			bad++
		}
		// A paused server has no UPS reading by definition. Space can legitimately be paused
		// while a planet is playing, so it must not make the telemetry check fail.
		if kind == "telemetry" && server.Running && !server.Paused && server.UPS == nil {
			bad++
			result.Details = append(result.Details, fmt.Sprintf("%s: no UPS telemetry", server.Name))
		}
	}

	if kind == "telemetry" {
		result.Summary = fmt.Sprintf("%d server(s), %d missing telemetry", len(status.Servers), bad)
	} else {
		result.Summary = fmt.Sprintf("%d server(s), %d unhealthy", len(status.Servers), bad)
	}
	if bad > 0 {
		result.Status = "error"
	} else {
		result.Status = "ok"
	}
	if activeProfileIsSingle() {
		result.Details = append(result.Details, "Connector mode: solo (fleet topology withheld)")
	} else {
		result.Details = append(result.Details, "Connector mode: multi (fleet topology pushed)")
	}
	return result
}

func debugSettings() debugResult {
	result := debugResult{Check: "settings", Status: "ok", Details: []string{}}
	if !hasActiveProfile() {
		result.Status = "error"
		result.Summary = "No active profile."
		return result
	}
	raw, ok := fleetSettingsBytes()
	if !ok {
		result.Status = "warn"
		result.Summary = "No server-settings.json is available."
		return result
	}
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		result.Status = "error"
		result.Summary = err.Error()
		return result
	}
	keys := []string{"only_admins_can_pause_the_game", "auto_pause", "auto_pause_when_players_connect", "autosave_interval"}
	for _, key := range keys {
		result.Details = append(result.Details, fmt.Sprintf("%s: %v", key, settings[key]))
	}
	if activeProfileIsSingle() {
		result.Summary = "Solo settings are owner-controlled."
	} else {
		result.Summary = "Fleet settings are manager-enforced where required."
	}
	return result
}
