package node

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The mods this node runs.
//
// The manager owns the set -- no single server knows what the others run -- and a
// node is told what to fetch, remembers it, and applies it before its server
// starts. That last part is why this file was rewritten: a set that arrives while
// the server is already up changes nothing, because Factorio reads mod-list.json
// at start, and the result was a node running without the connector mod and
// answering "unknown command" for its own interface.

type Mod struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	URL     string `json:"url,omitempty"`
}

type modEntry struct {
	File            string   `json:"file"`
	Name            string   `json:"name"`
	Version         string   `json:"version"`
	Title           string   `json:"title"`
	Author          string   `json:"author"`
	FactorioVersion string   `json:"factorio_version,omitempty"`
	Dependencies    []string `json:"dependencies,omitempty"`
	Enabled         bool     `json:"enabled"`
}

type modListEntry struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type modListFile struct {
	Mods []modListEntry `json:"mods"`
}

func (n *Node) modsDir() string {
	if paths, ok := n.activeProfile(); ok {
		return paths.ModsDir
	}
	return filepath.Join(n.dir, "mods")
}
func (n *Node) modList() string { return filepath.Join(n.modsDir(), "mod-list.json") }

// loadDesired reads the set this node was last told to run, so a node that
// restarts on its own still comes up with the mods the fleet is running.
func (n *Node) loadDesired() {
	raw, err := os.ReadFile(n.desiredPath())
	if err != nil {
		return
	}

	var mods []Mod
	if err := json.Unmarshal(raw, &mods); err != nil {
		log.Printf("[%s] %s is not a usable mod set: %v", n.instance, n.desiredPath(), err)
		return
	}

	n.mu.Lock()
	n.desired = mods
	n.mu.Unlock()

	log.Printf("[%s] remembered a mod set of %d", n.instance, len(mods))
}

func (n *Node) saveDesired(mods []Mod) error {
	encoded, err := json.MarshalIndent(mods, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(n.desiredPath()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(n.desiredPath(), encoded, 0o644)
}

// setMods records the fleet's set and applies it. Must be called from the loop.
//
// A running server is restarted, because installing a mod under one changes
// nothing until it starts again. That is a deliberate cost: the alternative is a
// node that looks like it took the set and is not running it.
func (n *Node) setMods(mods []Mod) (any, error) {
	n.mu.Lock()
	previous := append([]Mod(nil), n.desired...)
	n.desired = mods
	n.mu.Unlock()

	if err := n.saveDesired(mods); err != nil {
		log.Printf("[%s] could not record the mod set: %v", n.instance, err)
	}

	installed, err := n.applyMods(mods)
	if err != nil {
		return nil, err
	}

	// A version already on disk does not mean the running server is using it. The
	// manager pushes a set, the files land, and without this the old process keeps
	// the build it started with -- which is exactly how the fleet ran 0.36.19 while
	// the pinned set said 0.36.20. Restart when the set itself moved, not only when
	// a download happened.
	changed := !sameMods(previous, mods)

	restarted := false
	if (len(installed) > 0 || changed) && n.processRunning() {
		log.Printf("[%s] mod set changed, restarting to load it", n.instance)
		if err := n.restart(""); err != nil {
			return nil, fmt.Errorf("installed %v but the restart failed: %w", installed, err)
		}
		restarted = true
	}

	return map[string]any{"installed": installed, "restarted": restarted}, nil
}

// sameMods compares the builds a set names, ignoring order and download URL. A
// node that already has the right build does not need to restart because the
// manager rewrote the same version's source.
func sameMods(a, b []Mod) bool {
	if len(a) != len(b) {
		return false
	}

	versions := make(map[string]string, len(a))
	for _, mod := range a {
		versions[mod.Name] = mod.Version
	}
	for _, mod := range b {
		if versions[mod.Name] != mod.Version {
			return false
		}
	}
	return true
}

// applyDesiredMods is the pre-start call: whatever this node was last told, make
// sure it is on disk and enabled before the process comes up.
func (n *Node) applyDesiredMods() error {
	n.mu.Lock()
	desired := append([]Mod(nil), n.desired...)
	n.mu.Unlock()

	if len(desired) == 0 {
		return nil
	}

	_, err := n.applyMods(desired)
	return err
}

// applyMods puts the named mods in the mods directory and enables them.
//
// A version already on disk is left alone, and other versions of the same mod are
// removed, because two copies of one mod is the state Factorio refuses to load.
// The returned list names only what actually changed, which is what decides
// whether a restart is worth it.
func (n *Node) applyMods(mods []Mod) ([]string, error) {
	dir := n.modsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	var installed []string
	var missing []string

	for _, mod := range mods {
		if mod.Name == "" || mod.Version == "" {
			continue
		}

		target := filepath.Join(dir, fmt.Sprintf("%s_%s.zip", mod.Name, mod.Version))

		// The file name is not evidence. A 0.36.19 archive used to arrive at the
		// 0.36.20 name through the manager's old fallback, and Factorio loaded the
		// info.json inside it. Check the archive's own name and version, and replace
		// it rather than trusting either the file name or the cache.
		if fileExists(target) {
			entry := readModInfo(target)
			if entry.Name != mod.Name || entry.Version != mod.Version {
				log.Printf("[%s] %s holds %s %s, not %s %s; refetching",
					n.instance, filepath.Base(target), entry.Name, entry.Version, mod.Name, mod.Version)
				_ = os.Remove(target)
			}
		}

		if !fileExists(target) {
			if mod.URL == "" {
				log.Printf("[%s] %s %s is wanted but has no source", n.instance, mod.Name, mod.Version)
				missing = append(missing, fmt.Sprintf("%s %s (no source)", mod.Name, mod.Version))
				continue
			}

			log.Printf("[%s] fetching %s %s", n.instance, mod.Name, mod.Version)
			if err := fetchInto(mod.URL, target); err != nil {
				log.Printf("[%s] could not fetch %s: %v", n.instance, mod.Name, err)
				missing = append(missing, fmt.Sprintf("%s %s (%v)", mod.Name, mod.Version, err))
				continue
			}

			entry := readModInfo(target)
			if entry.Name != mod.Name || entry.Version != mod.Version {
				log.Printf("[%s] fetched %s but its info.json is %s %s; refusing",
					n.instance, filepath.Base(target), entry.Name, entry.Version)
				_ = os.Remove(target)
				missing = append(missing, fmt.Sprintf("%s %s (wrong archive)", mod.Name, mod.Version))
				continue
			}

			installed = append(installed, mod.Name+" "+mod.Version)
		}

		matches, _ := filepath.Glob(filepath.Join(dir, mod.Name+"_*.zip"))
		for _, match := range matches {
			if match != target {
				log.Printf("[%s] removing stale %s", n.instance, filepath.Base(match))
				_ = os.Remove(match)
			}
		}
	}

	if len(missing) > 0 {
		// A server that starts without the set it was told to run is a world that is
		// missing content, or one that desyncs the moment somebody joins. Refuse instead:
		// the manager retries the set, and the start reports why.
		return installed, fmt.Errorf("the mod set is incomplete: %s", strings.Join(missing, "; "))
	}

	if err := n.enableInModList(mods); err != nil {
		log.Printf("[%s] could not update mod-list.json: %v", n.instance, err)
	}

	return installed, nil
}

// enableInModList turns each mod on. Factorio does load a new zip without this,
// but a mod that is present and unlisted has its startup settings ignored, so the
// zip and the list have to agree or the install is silently half done.
func (n *Node) enableInModList(mods []Mod) error {
	path := n.modList()

	// Absent means the game has never started here. Letting Factorio write it is
	// safer than writing one that might omit the expansion mods.
	if !fileExists(path) {
		return nil
	}

	list, err := readModList(path)
	if err != nil {
		return err
	}

	for _, mod := range mods {
		if mod.Name == "" {
			continue
		}

		found := false
		for i := range list.Mods {
			if list.Mods[i].Name == mod.Name {
				list.Mods[i].Enabled = true
				found = true
				break
			}
		}
		if !found {
			list.Mods = append(list.Mods, modListEntry{Name: mod.Name, Enabled: true})
		}
	}

	return writeModList(path, list)
}

func readModList(path string) (modListFile, error) {
	var list modListFile

	raw, err := os.ReadFile(path)
	if err != nil {
		return list, err
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return list, err
	}
	return list, nil
}

func writeModList(path string, list modListFile) error {
	encoded, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, encoded, 0o644)
}

// listMods reports what is installed, reading each mod's own info.json.
//
// Reading the zip here rather than shipping it to the manager is the difference
// between one small request and one request per mod: a fleet with a hundred mods
// would otherwise be a hundred downloads on every page load.
func (n *Node) listMods() ([]modEntry, error) {
	dir := n.modsDir()

	list, err := readModList(n.modList())
	if err != nil {
		// A node that has never started has no list yet; every mod then reads as
		// disabled rather than the page failing outright.
		list = modListFile{}
	}

	enabled := map[string]bool{}
	for _, entry := range list.Mods {
		enabled[entry.Name] = entry.Enabled
	}

	matches, err := filepath.Glob(filepath.Join(dir, "*.zip"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)

	out := make([]modEntry, 0, len(matches))
	for _, match := range matches {
		entry := readModInfo(match)
		entry.Enabled = enabled[entry.Name]
		out = append(out, entry)
	}

	return out, nil
}

// readModInfo reads a mod zip's info.json, falling back to the file name for
// anything the archive does not say.
func readModInfo(path string) modEntry {
	entry := modEntry{File: filepath.Base(path)}
	entry.Name, entry.Version = splitModFileName(entry.File)

	archive, err := zip.OpenReader(path)
	if err != nil {
		return entry
	}
	defer archive.Close()

	for _, file := range archive.File {
		// A zip may hold several info.json files (a nested archive, a second mod),
		// and only the one at the top level describes this mod.
		if !strings.HasSuffix(file.Name, "info.json") || strings.Count(file.Name, "/") > 1 {
			continue
		}

		reader, err := file.Open()
		if err != nil {
			return entry
		}

		raw, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			return entry
		}

		var info struct {
			Name            string   `json:"name"`
			Version         string   `json:"version"`
			Title           string   `json:"title"`
			Author          string   `json:"author"`
			FactorioVersion string   `json:"factorio_version"`
			Dependencies    []string `json:"dependencies"`
		}
		if err := json.Unmarshal(raw, &info); err != nil {
			return entry
		}

		if info.Name != "" {
			entry.Name = info.Name
		}
		if info.Version != "" {
			entry.Version = info.Version
		}
		entry.Title = info.Title
		entry.Author = info.Author
		entry.FactorioVersion = info.FactorioVersion
		entry.Dependencies = info.Dependencies
		return entry
	}

	return entry
}

// splitModFileName reads name and version out of "name_version.zip".
//
// Everything after the last underscore is the version, because a mod name may
// contain one and a version never does.
func splitModFileName(file string) (string, string) {
	base := strings.TrimSuffix(file, ".zip")

	cut := strings.LastIndex(base, "_")
	if cut < 0 {
		return base, ""
	}

	return base[:cut], base[cut+1:]
}

// toggleMod edits mod-list.json rather than the zip, which is what "disabled"
// means to the game.
func (n *Node) toggleMod(name string, on bool) error {
	path := n.modList()

	list, err := readModList(path)
	if err != nil {
		return err
	}

	for i := range list.Mods {
		if list.Mods[i].Name == name {
			list.Mods[i].Enabled = on
			return writeModList(path, list)
		}
	}

	list.Mods = append(list.Mods, modListEntry{Name: name, Enabled: on})
	return writeModList(path, list)
}

func (n *Node) deleteMod(name string) error {
	matches, _ := filepath.Glob(filepath.Join(n.modsDir(), name+"_*.zip"))
	for _, match := range matches {
		if err := os.Remove(match); err != nil {
			return err
		}
	}

	path := n.modList()
	list, err := readModList(path)
	if err != nil {
		return nil
	}

	kept := make([]modListEntry, 0, len(list.Mods))
	for _, entry := range list.Mods {
		if entry.Name != name {
			kept = append(kept, entry)
		}
	}
	list.Mods = kept

	return writeModList(path, list)
}

// archiveMods streams every mod as one zip, which is what a mod pack download is.
func (n *Node) archiveMods(w io.Writer) error {
	matches, err := filepath.Glob(filepath.Join(n.modsDir(), "*.zip"))
	if err != nil {
		return err
	}

	writer := zip.NewWriter(w)
	defer writer.Close()

	for _, match := range matches {
		if err := copyIntoZip(writer, match); err != nil {
			return err
		}
	}

	return nil
}

func copyIntoZip(writer *zip.Writer, path string) error {
	source, err := os.Open(path)
	if err != nil {
		return err
	}
	defer source.Close()

	info, err := source.Stat()
	if err != nil {
		return err
	}

	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Method = zip.Deflate

	entry, err := writer.CreateHeader(header)
	if err != nil {
		return err
	}

	_, err = io.Copy(entry, source)
	return err
}

// fetchInto downloads a mod to a path, through a temporary name so a partial
// download is never left where the game would find it.
func fetchInto(url, target string) error {
	response, err := http.Get(url)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned %s", url, response.Status)
	}

	partial := target + ".part"
	file, err := os.Create(partial)
	if err != nil {
		return err
	}

	if _, err := io.Copy(file, response.Body); err != nil {
		file.Close()
		os.Remove(partial)
		return err
	}
	if err := file.Close(); err != nil {
		os.Remove(partial)
		return err
	}

	return os.Rename(partial, target)
}
