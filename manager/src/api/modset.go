package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
	"github.com/gorilla/mux"
)

// The fleet's mods.
//
// One set for the whole stack, owned here, because no single server knows what the
// others run -- that was true when the manager managed one server's directory, and
// it is more true now that it manages six. A node is told what to fetch, remembers
// it, and applies it before its server starts.
//
// A mod pack is a named copy of that set. Loading one makes it the set and pushes
// it, which is the whole of what "load a pack" can mean when the servers are not
// this machine's.

type FleetMod struct {
	Name            string `json:"name"`
	Version         string `json:"version"`
	URL             string `json:"url,omitempty"`
	Title           string `json:"title,omitempty"`
	Author          string `json:"author,omitempty"`
	FactorioVersion string `json:"factorio_version,omitempty"`
	Enabled         bool   `json:"enabled"`
}

type ModSet struct {
	Mods []FleetMod `json:"mods"`
}

type ModPack struct {
	Name     string     `json:"name"`
	Created  *time.Time `json:"created,omitempty"`
	Contents ModSet     `json:"mods"`
}

type PackList struct {
	Packs []ModPack `json:"packs"`
}

const (
	fleetSetFile = "mods.json"
	packListFile = "mod-packs.json"

	// The mod the whole stack depends on. Deleting it would leave every server
	// unable to route anybody, and the interface that would fix it is the interface
	// that cannot find the servers any more.
	connectorMod = "server-connector-mod"

	// Its released build, which is what a node with none of its own fetches. Pinned
	// rather than floating: every server has to run the same build of the mod that
	// routes between them, or routing behaves differently depending on which planet a
	// player is standing on.
	connectorVersion = "0.41.1"
	connectorRelease = "https://github.com/NovaProtocol/server-connector-mod/releases/download/v0.41.1/server-connector-mod_0.41.1.zip"

	// The connector's generic transport dependency. It is published separately so it can
	// be reused outside this project; the manager still holds its GitHub release as the
	// fallback because a node may not reach the mod portal.
	udpNetMod     = "udp-net"
	udpNetVersion = "1.0.1"
	udpNetRelease = "https://github.com/NovaProtocol/udp-net/releases/download/v1.0.1/udp-net_1.0.1.zip"

	// The operator's private debug channel. It is installed with the fleet but can be
	// switched off while every server is stopped. It is never removable: the manager
	// needs one known game-side entry point that does not depend on a player account.
	debugMod     = "multi-manager-debug"
	debugVersion = "0.2.2"
	debugRelease = "https://github.com/NovaProtocol/multi-manager-debug/releases/download/v0.2.2/multi-manager-debug_0.2.2.zip"
)

// protectedMods are the two entries the manager owns. A pack can copy them, but no
// endpoint is allowed to remove either one from the fleet's live set.
func protectedMod(name string) bool {
	return name == connectorMod || name == debugMod
}

func protectedModMessage(name string) string {
	return fmt.Sprintf("%s is required by the manager and cannot be removed", name)
}

const converterMod = "server-connector-converter"

const converterVersion = "0.1.2"

// converterZip is where the image keeps the private converter. It is baked in because the
// mod is not published anywhere: the manager is the only thing that installs it.
func converterZip() string {
	return "/opt/fsm/assets/" + converterMod + "_" + converterVersion + ".zip"
}

// conversionModSet is the fleet's enabled set plus the converter, which is what a node has to
// be running before it can be asked to convert. The converter is never part of the fleet's
// real set: it exists for the length of a conversion and is removed afterwards.
func conversionModSet() ModSet {
	set := loadModSet()
	out := ModSet{}

	for _, mod := range set.Mods {
		if mod.Enabled {
			out.Mods = append(out.Mods, mod)
		}
	}

	for _, mod := range out.Mods {
		if mod.Name == converterMod {
			return out
		}
	}

	out.Mods = append(out.Mods, FleetMod{
		Name: converterMod, Version: converterVersion, Enabled: true,
	})
	return out
}

// ensureModSet writes the default set the first time the manager runs.
//
// Without it a fresh deployment has an empty set, every server comes up without the mod
// that routes players, and that looks exactly like the mod being broken. Seeding from
// the release is what makes a first start work with nothing configured by hand.
// ensureModSet keeps the fleet's set carrying the connector mod this manager ships with.
//
// Both halves matter. A manager with no set writes one, so a first start runs the mod that
// routes players. A set that already exists is *reconciled*, because otherwise the file
// wins over the version in the code: a release would be published, the manager redeployed,
// and the fleet would go on running the build it already had, with nothing saying why.
// refreshConnector draws the connector mod fresh from its release.
//
// Every boot. The fleet's routing, its join rule and everything it reports live in that mod,
// so a stale copy is a fleet quietly running the rules of an older build. Fetching it here
// means what the fleet runs is what the release says, rather than whatever happened to be on
// disk from last time.
func refreshConnector() {
	refreshRelease(connectorMod, connectorVersion, connectorRelease)
}

func refreshUDPNet() {
	refreshRelease(udpNetMod, udpNetVersion, udpNetRelease)
}

func refreshDebug() {
	refreshRelease(debugMod, debugVersion, debugRelease)
}

// refreshRelease draws one pinned mod fresh from its GitHub release.
func refreshRelease(name, version, release string) {
	if _, err := profile.Active(); err != nil {
		log.Printf("mods: no active profile to draw %s into", name)
		return
	}

	response, err := http.Get(release)
	if err != nil {
		if local := bundledModRelease(name, version); local != "" {
			if writeErr := copyLocalRelease(local, name, version); writeErr == nil {
				log.Printf("mods: drew %s %s from the image fallback", name, version)
				return
			}
		}
		log.Printf("mods: could not draw %s: %v", name, err)
		return
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		if local := bundledModRelease(name, version); local != "" {
			if writeErr := copyLocalRelease(local, name, version); writeErr == nil {
				log.Printf("mods: drawing %s answered %d; using the image fallback", name, response.StatusCode)
				return
			}
		}
		log.Printf("mods: drawing %s answered %d", name, response.StatusCode)
		return
	}

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		log.Printf("mods: could not read the drawn %s: %v", name, err)
		return
	}

	dir := activeProfile().ModsDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("mods: %v", err)
		return
	}

	// One build, the one just drawn: an older zip beside it would be a second copy of the
	// same mod, which Factorio refuses to load at all.
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), name+"_") && strings.HasSuffix(entry.Name(), ".zip") {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}

	archive := fmt.Sprintf("%s_%s.zip", name, version)
	if err := os.WriteFile(filepath.Join(dir, archive), raw, 0o644); err != nil {
		log.Printf("mods: %v", err)
		return
	}

	log.Printf("mods: drew %s fresh from its release (%d bytes)", archive, len(raw))
}

func bundledModRelease(name, version string) string {
	path := filepath.Join("/opt/fsm/assets", fmt.Sprintf("%s_%s.zip", name, version))
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return ""
}

func copyLocalRelease(source, name, version string) error {
	dir := activeProfile().ModsDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), name+"_") && strings.HasSuffix(entry.Name(), ".zip") {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
	raw, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s_%s.zip", name, version)), raw, 0o644)
}

// upsertRelease makes one pinned mod present and enabled in the set. It returns whether the
// set changed.
func upsertRelease(set *ModSet, name, version, release string) bool {
	for i := range set.Mods {
		if set.Mods[i].Name != name {
			continue
		}
		if set.Mods[i].Version == version && set.Mods[i].URL == release {
			return false
		}
		log.Printf("mods: %s moves from %s to %s", name, set.Mods[i].Version, version)
		set.Mods[i].Version = version
		set.Mods[i].URL = release
		// Keep the operator's enabled/disabled choice across a manager restart. The
		// connector and the debug channel are deployable disabled; only their deletion
		// is forbidden.
		return true
	}
	log.Printf("mods: seeding the set with %s %s", name, version)
	set.Mods = append(set.Mods, FleetMod{Name: name, Version: version, URL: release, Enabled: true})
	return true
}

func ensureModSet() {
	if _, err := profile.Active(); err != nil {
		return
	}
	refreshConnector()
	refreshUDPNet()
	refreshDebug()

	set := loadModSet()
	hadDebug := false
	for _, mod := range set.Mods {
		if mod.Name == debugMod {
			hadDebug = true
			break
		}
	}
	changed := upsertRelease(&set, connectorMod, connectorVersion, connectorRelease)
	changed = upsertRelease(&set, udpNetMod, udpNetVersion, udpNetRelease) || changed
	changed = upsertRelease(&set, debugMod, debugVersion, debugRelease) || changed
	if !hadDebug {
		// Debug is optional. A new profile installs the pinned archive but leaves it
		// disabled until the operator turns debug mode on from the profile's Debug page.
		for i := range set.Mods {
			if set.Mods[i].Name == debugMod {
				set.Mods[i].Enabled = false
				break
			}
		}
	}

	if !changed {
		return
	}

	if err := saveModSet(set); err != nil {
		log.Printf("mods: could not write the set: %v", err)
	}
}

var setMu sync.Mutex

// What each server was last given, for the same reason the topology keeps it per server:
// a set that went out while one node was down has to reach it when it comes up.
var modSeen = map[string]string{}

// The mods file is written under one lock: two admins adding a mod at the same
// moment would otherwise each write a set missing the other's change.
func loadModSet() ModSet {
	var set ModSet

	raw, err := os.ReadFile(profilePath(fleetSetFile))
	if err != nil {
		return set
	}

	if err := json.Unmarshal(raw, &set); err != nil {
		log.Printf("ignoring an unreadable mod set: %v", err)
		return ModSet{}
	}

	return set
}

func saveModSet(set ModSet) error {
	sort.Slice(set.Mods, func(i, j int) bool { return set.Mods[i].Name < set.Mods[j].Name })

	encoded, err := json.MarshalIndent(set, "", "  ")
	if err != nil {
		return err
	}

	if err := os.MkdirAll(activeProfile().Dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(profilePath(fleetSetFile), encoded, 0o644)
}

func loadModPacks() PackList {
	var packs PackList

	raw, err := os.ReadFile(profilePath(packListFile))
	if err != nil {
		return packs
	}

	if err := json.Unmarshal(raw, &packs); err != nil {
		log.Printf("ignoring an unreadable pack list: %v", err)
		return PackList{}
	}

	sort.Slice(packs.Packs, func(i, j int) bool { return packs.Packs[i].Name < packs.Packs[j].Name })
	return packs
}

func saveModPacks(packs PackList) error {
	sort.Slice(packs.Packs, func(i, j int) bool { return packs.Packs[i].Name < packs.Packs[j].Name })

	encoded, err := json.MarshalIndent(packs, "", "  ")
	if err != nil {
		return err
	}

	if err := os.MkdirAll(activeProfile().Dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(profilePath(packListFile), encoded, 0o644)
}

// pushFleetMods hands the set to every node.
//
// Only when it changed: a node restarts its server to load a set that moved, so
// re-sending an identical set on every poll would be a restart on every poll.
// The mutex is held for the whole push, not just for the signature check: two callers
// arriving together would otherwise both decide the set had moved and push it twice,
// and one of those pushes restarts every server for nothing.
func pushFleetMods() {
	if !hasActiveProfile() {
		return
	}
	setMu.Lock()
	defer setMu.Unlock()

	set := loadModSet()

	enabled := []nodes.Mod{}
	disabled := []string{}
	for _, mod := range set.Mods {
		if mod.Enabled {
			enabled = append(enabled, nodes.Mod{
				Name:    mod.Name,
				Version: mod.Version,
				URL:     managerModURL(mod),
			})
		} else {
			disabled = append(disabled, mod.Name)
		}
	}

	signature := fmt.Sprintf("%v|%v", enabled, disabled)

	pushed := 0

	for _, node := range registry.Hosted() {
		// Reachable, not running: a node whose server is stopped is exactly the one that
		// can take a new mod set -- and a node whose server cannot start because of the
		// set it already has would otherwise never be given the one that fixes it.
		if !isReachable(node.ID) {
			continue
		}

		// What the node says it holds decides this too, versions included. A count alone
		// would call a node running an older build of the same mod up to date, which is how
		// one server ends up a release behind the rest of the fleet.
		if modSeen[node.ID] == signature && reportedModSetMatches(node.ID, enabled) {
			continue
		}

		var result map[string]any
		if err := registry.Post(node, "/mods", map[string]any{"mods": enabled}, &result, nodes.WriteTimeout); err != nil {
			log.Printf("mods: %s did not take the set: %v", node.ID, err)
			continue
		}

		for _, name := range disabled {
			_ = registry.Post(node, "/mods/toggle", map[string]any{"name": name, "enabled": false}, nil, nodes.WriteTimeout)
		}

		modSeen[node.ID] = signature
		pushed++
		log.Printf("mods: %s", node.ID)
	}

	_ = pushed
}

// managerModURL is the link a node is given for a mod.
//
// The manager holds the exact archives -- including the ones somebody uploaded by hand, which
// have no portal address at all -- so a node is handed the manager's own file whenever it has
// one. Handing it the portal URL instead is what left a new custom instance with only the
// connector: every other mod had no source, and the node logged it every poll.
func managerModURL(mod FleetMod) string {
	if file := localModArchive(mod.Name, mod.Version); file != "" {
		return managerInternalURL + "/" + file
	}
	return portalDownloadURL(mod.URL)
}

// The manager and the node master share one container now, so the internal mod archive is
// on loopback rather than a sibling container name.
const managerInternalURL = "http://127.0.0.1/internal/mods"

// localModArchive is the manager's own copy of a mod, and only the exact
// version. Falling back to whichever single build happened to be on disk is how
// a 0.36.52 archive was handed out under the name of the 0.36.52 pin: the node
// fetched it, Factorio read the older info.json, and the fleet kept running the
// old build. If the exact file is absent the node is given the set's URL, which
// for the connector is its GitHub release.
func localModArchive(name, version string) string {
	exact := filepath.Join(activeProfile().ModsDir, fmt.Sprintf("%s_%s.zip", name, version))
	if _, err := os.Stat(exact); err == nil {
		return filepath.Base(exact)
	}
	return ""
}

// InternalModFile serves a mod archive to a node on the stack's own network. It has no
// session: a node has no account, and this is the manager's own set, not a secret.
func InternalModFile(w http.ResponseWriter, r *http.Request) {
	file := filepath.Base(mux.Vars(r)["file"])
	if !strings.HasSuffix(file, ".zip") {
		http.NotFound(w, r)
		return
	}

	path := filepath.Join(activeProfile().ModsDir, file)
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	http.ServeFile(w, r, path)
}

// portalDownloadURL is the link a node is given for a mod.
//
// The mod portal answers with a path rather than a URL -- "/download/RateCalculator/6ad1446d" --
// and a node fetches exactly what it is handed, so a stored path is a mod that can never be
// installed: every push fails with "unsupported protocol scheme", the node never reports the
// full set, and the fleet cannot start. The portal's own site is the only host that serves such
// a path, so that is what a relative one is resolved against -- here, where the set leaves the
// manager, so a path already stored is repaired on the next push rather than only on the next
// install.
func portalDownloadURL(url string) string {
	if strings.HasPrefix(url, "/") {
		return "https://mods.factorio.com" + url
	}
	return url
}

// reportedModSetMatches is whether a node's last report says it holds exactly this set.
func reportedModSetMatches(id string, enabled []nodes.Mod) bool {
	boardMu.RLock()
	defer boardMu.RUnlock()

	state, known := board[id]
	if !known || !state.Reachable {
		return false
	}

	reported := map[string]string{}
	for _, mod := range state.Installed {
		reported[mod.Name] = mod.Version
	}
	if len(reported) != len(enabled) {
		return false
	}

	for _, mod := range enabled {
		if reported[mod.Name] != mod.Version {
			return false
		}
	}

	return true
}

// fetchInstalled reads one node's installed mods.
func fetchInstalled(node nodes.Node) ([]nodes.ModEntry, error) {
	var entries []nodes.ModEntry
	if err := registry.Read(node, "/mods", &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// ListInstalledModsHandler reports the fleet's set, with each server's own state
// alongside it.
//
// The response keeps the shape the mods page already renders -- a "mods" array of
// {name, title, author, version, factorio_version, enabled} -- and adds where each
// entry stands on each server, because "installed" is now a question with six
// answers.
func ListInstalledModsHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	set := loadModSet()

	installed := map[string]map[string]bool{}
	for _, node := range registry.Hosted() {
		entries, err := fetchInstalled(node)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if installed[entry.Name] == nil {
				installed[entry.Name] = map[string]bool{}
			}
			installed[entry.Name][node.ID] = true
		}
	}

	// What the servers say about each mod, which is what the page shows: a set entry is a
	// name, a version and a place to get it from, and the title, the author and the game
	// version it targets are read out of the mod's own info.json on a server.
	meta := map[string]nodes.ModEntry{}
	for _, node := range registry.Hosted() {
		entries, err := fetchInstalled(node)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			meta[entry.Name] = entry
		}
	}

	mods := []map[string]interface{}{}
	for _, mod := range set.Mods {
		where := map[string]bool{}
		for id := range installed[mod.Name] {
			where[id] = true
		}

		title, author, gameVersion := mod.Title, mod.Author, mod.FactorioVersion
		if entry, known := meta[mod.Name]; known {
			if title == "" {
				title = entry.Title
			}
			if author == "" {
				author = entry.Author
			}
			if gameVersion == "" {
				gameVersion = entry.FactorioVersion
			}
		}

		mods = append(mods, map[string]interface{}{
			"name":             mod.Name,
			"title":            title,
			"author":           author,
			"version":          mod.Version,
			"factorio_version": gameVersion,
			// A mod whose game version is the one the fleet runs is compatible with it:
			// "2.1" against the fleet's "2.1.22".
			"compatibility": compatibleWithFleet(gameVersion),
			"enabled":       mod.Enabled,
			"protected":     protectedMod(mod.Name),
			"installed_on":  where,
		})
	}

	// A bare array, because the mods page hands this straight to the component that
	// maps it. Which servers have the mod is carried per entry instead.
	resp = mods
}

func ModToggleHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var request struct {
		Name string `json:"name"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	// The connector and the debug channel are required entries, but the operator may
	// switch either off while every server is stopped. Changing a live server's set is
	// not allowed: the UI hides these controls then, and the API refuses it here rather
	// than restarting a running world out from under its players.
	if protectedMod(request.Name) && firstRunningHosted() != "" {
		resp = fmt.Sprintf("Stop every server before toggling %s", request.Name)
		w.WriteHeader(http.StatusConflict)
		return
	}

	setMu.Lock()
	set := loadModSet()

	found := false
	for i := range set.Mods {
		if set.Mods[i].Name == request.Name {
			set.Mods[i].Enabled = !set.Mods[i].Enabled
			request.Name = set.Mods[i].Name
			found = true
			break
		}
	}

	if !found {
		setMu.Unlock()
		resp = fmt.Sprintf("Mod %s is not in the fleet's set", request.Name)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	err := saveModSet(set)
	setMu.Unlock()

	if err != nil {
		resp = fmt.Sprintf("Error saving the mod set: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	safeGo("a mod push", pushFleetMods)
	resp = fmt.Sprintf("Toggled mod: %s", request.Name)
}

func ModDeleteHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var request struct {
		Name string `json:"name"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	if protectedMod(request.Name) {
		resp = protectedModMessage(request.Name)
		w.WriteHeader(http.StatusConflict)
		return
	}

	setMu.Lock()
	set := loadModSet()

	kept := make([]FleetMod, 0, len(set.Mods))
	for _, mod := range set.Mods {
		if mod.Name != request.Name {
			kept = append(kept, mod)
		}
	}
	set.Mods = kept

	err := saveModSet(set)
	setMu.Unlock()

	if err != nil {
		resp = fmt.Sprintf("Error saving the mod set: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	// Removing it from the set stops it being installed anywhere again; taking the
	// zip off each server is what makes the removal real.
	for _, node := range registry.Hosted() {
		if err := registry.Delete(node, "/mods/"+request.Name, nodes.WriteTimeout); err != nil {
			log.Printf("mods: %s could not remove %s: %v", node.ID, request.Name, err)
		}
	}

	resp = fmt.Sprintf("Removed mod: %s", request.Name)
}

func ModDeleteAllHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	setMu.Lock()
	set := loadModSet()

	// The connector and the debug channel survive: the first routes players, and the
	// second is the manager's known game-side diagnostic entry point. Neither can be
	// recreated from a listing that no longer knows the server.
	kept := []FleetMod{}
	for _, mod := range set.Mods {
		if protectedMod(mod.Name) {
			kept = append(kept, mod)
			continue
		}

		for _, node := range registry.Hosted() {
			if err := registry.Delete(node, "/mods/"+mod.Name, nodes.WriteTimeout); err != nil {
				log.Printf("mods: %s could not remove %s: %v", node.ID, mod.Name, err)
			}
		}
	}
	set.Mods = kept

	err := saveModSet(set)
	setMu.Unlock()

	if err != nil {
		resp = fmt.Sprintf("Error saving the mod set: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = "All mods removed except the required connector and debug mods"
}

// ModUpdateHandler moves a fleet mod to a new release.
func ModUpdateHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var request struct {
		ModName     string `json:"modName"`
		DownloadURL string `json:"downloadUrl"`
		FileName    string `json:"fileName"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	name, version := splitModFileName(request.FileName)
	if name == "" {
		name = request.ModName
	}

	setMu.Lock()
	set := loadModSet()

	found := false
	for i := range set.Mods {
		if set.Mods[i].Name == request.ModName {
			set.Mods[i].Version = version
			set.Mods[i].URL = request.DownloadURL
			found = true
			break
		}
	}
	if !found {
		set.Mods = append(set.Mods, FleetMod{Name: name, Version: version, URL: request.DownloadURL, Enabled: true})
	}

	err := saveModSet(set)
	setMu.Unlock()

	if err != nil {
		resp = fmt.Sprintf("Error saving the mod set: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	safeGo("a mod push", pushFleetMods)
	resp = fmt.Sprintf("Updated mod %s to %s", name, version)
}

// ModUploadHandler takes a mod zip and puts it on every server.
//
// A mod uploaded rather than fetched from the portal has no URL, so the nodes
// cannot download it -- so the bytes go to them directly, in the one place the game
// will look for them, and the set carries the name and version without a source.
func ModUploadHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	reader, err := r.MultipartReader()
	if err != nil {
		resp = fmt.Sprintf("cannot read the upload: %s", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	added := []string{}

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			resp = fmt.Sprintf("cannot read the upload: %s", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		if part.FormName() != "mod_file" {
			part.Close()
			continue
		}

		raw, err := io.ReadAll(part)
		part.Close()
		if err != nil {
			resp = fmt.Sprintf("cannot read the uploaded mod: %s", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		name, version, info, err := readModZip(raw)
		if err != nil {
			resp = err.Error()
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		fileName := fmt.Sprintf("%s_%s.zip", name, version)
		for _, node := range registry.Hosted() {
			if err := registry.Put(node, "/files/mods/"+fileName, strings.NewReader(string(raw)), nil, nodes.WriteTimeout); err != nil {
				log.Printf("mods: %s refused %s: %v", node.ID, fileName, err)
			}
		}

		setMu.Lock()
		set := loadModSet()

		replaced := false
		for i := range set.Mods {
			if set.Mods[i].Name == name {
				set.Mods[i].Version = version
				set.Mods[i].URL = ""
				replaced = true
				break
			}
		}
		if !replaced {
			set.Mods = append(set.Mods, FleetMod{
				Name:            name,
				Version:         version,
				Title:           info.Title,
				Author:          info.Author,
				FactorioVersion: info.FactorioVersion,
				Enabled:         true,
			})
		}

		err = saveModSet(set)
		setMu.Unlock()

		if err != nil {
			resp = fmt.Sprintf("Error saving the mod set: %s", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		added = append(added, name+" "+version)
	}

	if len(added) == 0 {
		resp = "No mod files in the upload"
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	safeGo("a mod push", pushFleetMods)
	resp = fmt.Sprintf("Uploaded: %s", strings.Join(added, ", "))
}

func ModDownloadHandler(w http.ResponseWriter, r *http.Request) {
	// The mods live in the active profile now, not on a node. A download must work with
	// every server stopped and during a conversion; asking an instance would make a
	// backup depend on a game being up.
	dir := activeProfile().ModsDir
	entries, err := os.ReadDir(dir)
	if err != nil {
		fail(w, http.StatusNotFound, "the active profile has no mods directory: %s", err)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="mods.zip"`)

	archive := zip.NewWriter(w)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".zip") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		source, err := os.Open(path)
		if err != nil {
			log.Printf("mods: could not open %s: %v", entry.Name(), err)
			continue
		}
		info, err := source.Stat()
		if err != nil {
			source.Close()
			continue
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			source.Close()
			continue
		}
		header.Name = entry.Name()
		header.Method = zip.Deflate
		writer, err := archive.CreateHeader(header)
		if err == nil {
			_, err = io.Copy(writer, source)
		}
		source.Close()
		if err != nil {
			log.Printf("mods: could not add %s to the archive: %v", entry.Name(), err)
		}
	}
	if err := archive.Close(); err != nil {
		log.Printf("mods: could not finish the archive: %v", err)
	}
}

// LoadModsFromSaveHandler reports what a save expects: the version that wrote it
// and the mods it was played with.
func LoadModsFromSaveHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var request struct {
		Name string `json:"saveFile"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	header, err := readSaveHeader(node, request.Name)
	if err != nil {
		resp = err.Error()
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = header
}

// --- mod packs ---

func ModPackListHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	packs := loadModPacks()
	if packs.Packs == nil {
		packs.Packs = []ModPack{}
	}

	WriteResponse(w, packs.Packs)
}

// ModPackCreateHandler snapshots the fleet's current set under a name.
func ModPackCreateHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var request struct {
		Name string `json:"name"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	if strings.TrimSpace(request.Name) == "" {
		resp = "A pack needs a name"
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	setMu.Lock()
	packs := loadModPacks()

	for i := range packs.Packs {
		if packs.Packs[i].Name == request.Name {
			setMu.Unlock()
			resp = fmt.Sprintf("A pack named %s already exists", request.Name)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}

	now := time.Now()
	packs.Packs = append(packs.Packs, ModPack{Name: request.Name, Created: &now, Contents: loadModSet()})
	err := saveModPacks(packs)
	setMu.Unlock()

	if err != nil {
		resp = fmt.Sprintf("Error saving the pack list: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = fmt.Sprintf("Created mod pack: %s", request.Name)
}

func ModPackDeleteHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	name := muxVar(r, "modpack")

	setMu.Lock()
	packs := loadModPacks()

	kept := []ModPack{}
	for _, pack := range packs.Packs {
		if pack.Name != name {
			kept = append(kept, pack)
		}
	}

	if len(kept) == len(packs.Packs) {
		setMu.Unlock()
		resp = fmt.Sprintf("No pack named %s", name)
		w.WriteHeader(http.StatusNotFound)
		return
	}

	packs.Packs = kept
	err := saveModPacks(packs)
	setMu.Unlock()

	if err != nil {
		resp = fmt.Sprintf("Error saving the pack list: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = fmt.Sprintf("Removed mod pack: %s", name)
}

// ModPackDownloadHandler streams a pack as zips.
//
// The pack's entries are a set, not a folder of files, so the archive is built from the
// exact builds the pack names in the active profile.
func ModPackDownloadHandler(w http.ResponseWriter, r *http.Request) {
	pack, found := findPack(muxVar(r, "modpack"))
	if !found {
		fail(w, http.StatusNotFound, "no such pack")
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.zip\"", muxVar(r, "modpack")))

	// A pack is its archives, and they are in the active profile. It must download with
	// every server stopped; asking a node would make the pack depend on a game.
	dir := activeProfile().ModsDir
	archive := zip.NewWriter(w)
	for _, mod := range pack.Contents.Mods {
		name := fmt.Sprintf("%s_%s.zip", mod.Name, mod.Version)
		source, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			log.Printf("mods: pack %s is missing %s: %v", pack.Name, name, err)
			continue
		}
		info, err := source.Stat()
		if err != nil {
			source.Close()
			continue
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			source.Close()
			continue
		}
		header.Name = name
		header.Method = zip.Deflate
		writer, err := archive.CreateHeader(header)
		if err == nil {
			_, err = io.Copy(writer, source)
		}
		source.Close()
		if err != nil {
			log.Printf("mods: pack %s could not add %s: %v", pack.Name, name, err)
		}
	}
	if err := archive.Close(); err != nil {
		log.Printf("mods: pack %s could not finish the archive: %v", pack.Name, err)
	}
}

// ModPackLoadHandler makes a pack the fleet's set. Every server is told, and a
// running one restarts to load it.
func ModPackLoadHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	name := muxVar(r, "modpack")

	pack, found := findPack(name)
	if !found {
		resp = fmt.Sprintf("No pack named %s", name)
		w.WriteHeader(http.StatusNotFound)
		return
	}

	setMu.Lock()
	err := saveModSet(pack.Contents)
	setMu.Unlock()

	if err != nil {
		resp = fmt.Sprintf("Error saving the mod set: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	pushFleetMods()
	resp = fmt.Sprintf("Loaded mod pack: %s", name)
}

func ModPackModListHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	pack, found := findPack(muxVar(r, "modpack"))
	if !found {
		WriteResponse(w, "no such pack")
		w.WriteHeader(http.StatusNotFound)
		return
	}

	WriteResponse(w, pack.Contents)
}

func ModPackModToggleHandler(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Name string `json:"name"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	editPack(w, muxVar(r, "modpack"), func(set *ModSet) error {
		for i := range set.Mods {
			if set.Mods[i].Name == request.Name {
				set.Mods[i].Enabled = !set.Mods[i].Enabled
				return nil
			}
		}
		return fmt.Errorf("mod %s is not in this pack", request.Name)
	})
}

func ModPackModDeleteHandler(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Name string `json:"name"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	editPack(w, muxVar(r, "modpack"), func(set *ModSet) error {
		if protectedMod(request.Name) {
			return fmt.Errorf("%s", protectedModMessage(request.Name))
		}
		kept := []FleetMod{}
		for _, mod := range set.Mods {
			if mod.Name != request.Name {
				kept = append(kept, mod)
			}
		}
		if len(kept) == len(set.Mods) {
			return fmt.Errorf("mod %s is not in this pack", request.Name)
		}
		set.Mods = kept
		return nil
	})
}

func ModPackModDeleteAllHandler(w http.ResponseWriter, r *http.Request) {
	editPack(w, muxVar(r, "modpack"), func(set *ModSet) error {
		kept := []FleetMod{}
		for _, mod := range set.Mods {
			if protectedMod(mod.Name) {
				kept = append(kept, mod)
			}
		}
		set.Mods = kept
		return nil
	})
}

func ModPackModUpdateHandler(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ModName     string `json:"modName"`
		DownloadURL string `json:"downloadUrl"`
		FileName    string `json:"fileName"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	_, version := splitModFileName(request.FileName)

	editPack(w, muxVar(r, "modpack"), func(set *ModSet) error {
		for i := range set.Mods {
			if set.Mods[i].Name == request.ModName {
				set.Mods[i].Version = version
				set.Mods[i].URL = request.DownloadURL
				return nil
			}
		}
		return fmt.Errorf("mod %s is not in this pack", request.ModName)
	})
}

// ModPackModPortalInstallHandler adds a mod from the portal to a pack.
func ModPackModPortalInstallHandler(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ModName     string `json:"modName"`
		DownloadURL string `json:"downloadUrl"`
		FileName    string `json:"fileName"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	name, version := splitModFileName(request.FileName)
	if name == "" {
		name = request.ModName
	}

	editPack(w, muxVar(r, "modpack"), func(set *ModSet) error {
		for i := range set.Mods {
			if set.Mods[i].Name == name {
				set.Mods[i].Version = version
				set.Mods[i].URL = request.DownloadURL
				return nil
			}
		}

		set.Mods = append(set.Mods, FleetMod{Name: name, Version: version, URL: request.DownloadURL, Enabled: true})
		return nil
	})
}

// ModPackModPortalInstallMultipleHandler adds several portal mods to a pack.
func ModPackModPortalInstallMultipleHandler(w http.ResponseWriter, r *http.Request) {
	var request []struct {
		ModName     string `json:"modName"`
		DownloadURL string `json:"downloadUrl"`
		FileName    string `json:"fileName"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	editPack(w, muxVar(r, "modpack"), func(set *ModSet) error {
		for _, entry := range request {
			name, version := splitModFileName(entry.FileName)
			if name == "" {
				name = entry.ModName
			}

			replaced := false
			for i := range set.Mods {
				if set.Mods[i].Name == name {
					set.Mods[i].Version = version
					set.Mods[i].URL = entry.DownloadURL
					replaced = true
					break
				}
			}
			if !replaced {
				set.Mods = append(set.Mods, FleetMod{Name: name, Version: version, URL: entry.DownloadURL, Enabled: true})
			}
		}
		return nil
	})
}

func findPack(name string) (ModPack, bool) {
	packs := loadModPacks()
	for _, pack := range packs.Packs {
		if pack.Name == name {
			return pack, true
		}
	}
	return ModPack{}, false
}

// editPack applies one change to one pack under the lock, and answers the same way
// for every pack endpoint.
func editPack(w http.ResponseWriter, name string, change func(*ModSet) error) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	setMu.Lock()

	packs := loadModPacks()
	index := -1
	for i := range packs.Packs {
		if packs.Packs[i].Name == name {
			index = i
			break
		}
	}

	if index < 0 {
		setMu.Unlock()
		resp = fmt.Sprintf("No pack named %s", name)
		w.WriteHeader(http.StatusNotFound)
		return
	}

	if err := change(&packs.Packs[index].Contents); err != nil {
		setMu.Unlock()
		resp = err.Error()
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	err := saveModPacks(packs)
	setMu.Unlock()

	if err != nil {
		resp = fmt.Sprintf("Error saving the pack list: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = "Pack updated"
}

// modZipInfo is the part of a mod's info.json the fleet set keeps.
type modZipInfo struct {
	Name            string `json:"name"`
	Version         string `json:"version"`
	Title           string `json:"title"`
	Author          string `json:"author"`
	FactorioVersion string `json:"factorio_version"`
}

// readModZip reads a mod's name and version out of the archive it is.
//
// The archive itself is authoritative: a file called anything_1.2.3.zip can hold a
// mod named something else, and the game loads what is inside, so trusting the file
// name would add a mod the servers cannot then find.
func readModZip(raw []byte) (string, string, modZipInfo, error) {
	var info modZipInfo

	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", "", info, fmt.Errorf("that is not a zip archive: %v", err)
	}

	for _, file := range archive.File {
		if !strings.HasSuffix(file.Name, "info.json") || strings.Count(file.Name, "/") > 1 {
			continue
		}

		reader, err := file.Open()
		if err != nil {
			continue
		}

		content, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			continue
		}

		if err := json.Unmarshal(content, &info); err != nil {
			return "", "", info, fmt.Errorf("that zip's info.json is unreadable: %v", err)
		}

		if info.Name == "" || info.Version == "" {
			return "", "", info, fmt.Errorf("that zip's info.json names no mod or version")
		}

		return info.Name, info.Version, info, nil
	}

	return "", "", info, fmt.Errorf("that zip holds no info.json, so it is not a mod")
}

// splitModFileName reads name and version out of "name_version.zip".
func splitModFileName(file string) (string, string) {
	base := strings.TrimSuffix(filepath.Base(file), ".zip")

	cut := strings.LastIndex(base, "_")
	if cut < 0 {
		return base, ""
	}

	return base[:cut], base[cut+1:]
}

// ReadFromRequestBody decodes a JSON body, answering the caller on failure.
func ReadFromRequestBody(w http.ResponseWriter, r *http.Request, data interface{}) (resp interface{}, err error) {
	body, resp, err := ReadRequestBody(w, r)
	if err != nil {
		return resp, err
	}

	err = json.Unmarshal(body, data)
	if err != nil {
		resp = fmt.Sprintf("Unable to parse the request body: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusBadRequest)
	}

	return resp, err
}

func muxVar(r *http.Request, name string) string {
	return mux.Vars(r)[name]
}

// compatibleWithFleet answers whether a mod targets the game version the fleet runs.
func compatibleWithFleet(modTarget string) bool {
	if modTarget == "" {
		return true
	}

	for _, node := range registry.Hosted() {
		health, err := registry.Health(node)
		if err != nil || !health.Running {
			continue
		}
		return strings.HasPrefix(health.Version, modTarget)
	}

	return true
}
