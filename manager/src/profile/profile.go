// Package profile owns the manager's world state: one directory per profile, the active
// pointer, and the per-instance runtime files a Factorio server starts with.
//
// The package is deliberately free of manager and node imports. Both packages use it, and a
// profile is a filesystem contract rather than an API contract.
package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultRoot is where compose mounts the profile volume.
	DefaultRoot = "/data/profile"

	activeFile = "active"
	metaFile   = "profile.json"

	// FormatVersion is bumped when the on-disk layout changes.
	FormatVersion = 1
)

// Defaults are what a new profile is seeded with. The manager supplies them because the
// bundled Factorio install and the connector archive are its business, not this package's.
type Defaults struct {
	Type             string
	Config           []byte
	ServerSettings   []byte
	MapGen           []byte
	ConnectorName    string
	ConnectorVersion string
	ConnectorZip     []byte
}

// Profile kinds. Existing profiles have no type in profile.json and are multi-server.
const (
	TypeMulti  = "multi"
	TypeSingle = "single"
)

// Meta is profile.json.
type Meta struct {
	Name            string    `json:"name"`
	CreatedAt       time.Time `json:"created_at"`
	Format          int       `json:"format"`
	Type            string    `json:"type,omitempty"`
	FactorioVersion string    `json:"factorio_version,omitempty"`
	ImportedFrom    string    `json:"imported_from,omitempty"`
}

// Kind normalises a missing old type to multi.
func (m Meta) Kind() string {
	if m.Type == TypeSingle {
		return TypeSingle
	}
	return TypeMulti
}

// Paths is every path inside one profile. It is a value, not a handle: nothing here opens
// files until a caller uses a path.
type Paths struct {
	Name        string
	Dir         string
	Config      string
	Settings    string
	MapGen      string
	ModsDir     string
	SavesDir    string
	AutosaveDir string
	RuntimeDir  string
	MetaDir     string
	Manifest    string
	Packs       string
}

// Summary is one row of the profile list.
type Summary struct {
	Name            string    `json:"name"`
	Active          bool      `json:"active"`
	CreatedAt       time.Time `json:"created_at"`
	LastPlayedAt    time.Time `json:"last_played_at,omitempty"`
	SizeBytes       int64     `json:"size_bytes"`
	Type            string    `json:"type"`
	LiveSaves       int       `json:"live_saves"`
	Autosaves       int       `json:"autosaves"`
	Mods            int       `json:"mods"`
	FactorioVersion string    `json:"factorio_version,omitempty"`
}

// Mod mirrors the manager's mod manifest shape without importing the manager.
type Mod struct {
	Name            string `json:"name"`
	Version         string `json:"version"`
	URL             string `json:"url,omitempty"`
	Title           string `json:"title,omitempty"`
	Author          string `json:"author,omitempty"`
	FactorioVersion string `json:"factorio_version,omitempty"`
	Enabled         bool   `json:"enabled"`
}

type modSet struct {
	Mods []Mod `json:"mods"`
}

type packList struct {
	Packs []any `json:"packs"`
}

var root = DefaultRoot

// Root is the directory holding every profile and the active pointer.
func Root() string { return root }

// SetRoot points the package somewhere else. Tests use it; the manager calls it once from
// its own configuration.
func SetRoot(dir string) {
	if strings.TrimSpace(dir) != "" {
		root = dir
	}
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ValidName is the whole path-safety rule: a profile name is one lowercase segment. An
// underscore is allowed because converted profiles are named with a _converted suffix.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// PathsFor builds every path for a profile name. The name must be validated by the caller.
func PathsFor(name string) Paths {
	dir := filepath.Join(root, name)
	return Paths{
		Name:        name,
		Dir:         dir,
		Config:      filepath.Join(dir, "config.ini"),
		Settings:    filepath.Join(dir, "server-settings.json"),
		MapGen:      filepath.Join(dir, "map-gen-settings.json"),
		ModsDir:     filepath.Join(dir, "mods"),
		SavesDir:    filepath.Join(dir, "saves"),
		AutosaveDir: filepath.Join(dir, "autosave"),
		RuntimeDir:  filepath.Join(dir, "runtime"),
		MetaDir:     filepath.Join(dir, "meta"),
		Manifest:    filepath.Join(dir, "mods.json"),
		Packs:       filepath.Join(dir, "mod-packs.json"),
	}
}

// ActiveName reads the active pointer.
func ActiveName() (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, activeFile))
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(string(raw))
	if !ValidName(name) {
		return "", fmt.Errorf("the active profile name %q is not valid", name)
	}
	return name, nil
}

// Active resolves the active profile and checks that its directory exists.
func Active() (Paths, error) {
	name, err := ActiveName()
	if err != nil {
		return Paths{}, err
	}
	paths := PathsFor(name)
	info, err := os.Stat(paths.Dir)
	if err != nil {
		return Paths{}, fmt.Errorf("active profile %q is missing: %w", name, err)
	}
	if !info.IsDir() {
		return Paths{}, fmt.Errorf("active profile %q is not a directory", name)
	}
	return paths, nil
}

// EnsureActive returns the active profile, creating a default one if the root is empty and
// adopting the first profile if only the pointer is missing.
func EnsureActive(defaults Defaults) (Paths, error) {
	if paths, err := Active(); err == nil {
		return paths, nil
	}

	summaries, err := List()
	if err != nil {
		return Paths{}, err
	}
	if len(summaries) == 0 {
		if _, err := Create("default", defaults); err != nil {
			return Paths{}, err
		}
		if err := Activate("default"); err != nil {
			return Paths{}, err
		}
		return PathsFor("default"), nil
	}

	if err := Activate(summaries[0].Name); err != nil {
		return Paths{}, err
	}
	return PathsFor(summaries[0].Name), nil
}

// Create writes a new profile. It refuses an existing non-empty directory rather than
// overwriting a world somebody may still want.
func Create(name string, defaults Defaults) (Paths, error) {
	if !ValidName(name) {
		return Paths{}, fmt.Errorf("a profile name is lowercase letters, digits and hyphens, up to 63 characters")
	}

	paths := PathsFor(name)
	if entries, err := os.ReadDir(paths.Dir); err == nil && len(entries) > 0 {
		return Paths{}, fmt.Errorf("profile %q already exists", name)
	}

	for _, dir := range []string{
		paths.Dir, paths.ModsDir, paths.SavesDir, paths.AutosaveDir,
		paths.RuntimeDir, paths.MetaDir,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Paths{}, err
		}
	}

	config := defaults.Config
	if len(strings.TrimSpace(string(config))) == 0 {
		config = []byte("[general]\nlocale=en\n")
	}
	settings := defaults.ServerSettings
	if len(strings.TrimSpace(string(settings))) == 0 {
		settings = []byte("{}")
	}
	mapGen := defaults.MapGen
	if len(strings.TrimSpace(string(mapGen))) == 0 {
		mapGen = []byte("{}")
	}

	for path, raw := range map[string][]byte{
		paths.Config:   config,
		paths.Settings: settings,
		paths.MapGen:   mapGen,
	} {
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			return Paths{}, err
		}
	}

	set := modSet{Mods: []Mod{}}
	if len(defaults.ConnectorZip) > 0 && defaults.ConnectorName != "" && defaults.ConnectorVersion != "" {
		file := fmt.Sprintf("%s_%s.zip", defaults.ConnectorName, defaults.ConnectorVersion)
		if err := os.WriteFile(filepath.Join(paths.ModsDir, file), defaults.ConnectorZip, 0o644); err != nil {
			return Paths{}, err
		}
		set.Mods = append(set.Mods, Mod{
			Name: defaults.ConnectorName, Version: defaults.ConnectorVersion, Enabled: true,
		})
	}

	encoded, err := json.MarshalIndent(set, "", "  ")
	if err != nil {
		return Paths{}, err
	}
	if err := os.WriteFile(paths.Manifest, encoded, 0o644); err != nil {
		return Paths{}, err
	}

	packs, _ := json.MarshalIndent(packList{Packs: []any{}}, "", "  ")
	if err := os.WriteFile(paths.Packs, packs, 0o644); err != nil {
		return Paths{}, err
	}

	kind := defaults.Type
	if kind != TypeSingle {
		kind = TypeMulti
	}
	if err := SaveMeta(paths, Meta{
		Name:      name,
		CreatedAt: time.Now().UTC(),
		Format:    FormatVersion,
		Type:      kind,
	}); err != nil {
		return Paths{}, err
	}

	return paths, nil
}

// Activate writes the pointer atomically, so a crash leaves either the old name or the new
// one rather than a half-written pointer.
func Activate(name string) error {
	if !ValidName(name) {
		return fmt.Errorf("invalid profile name %q", name)
	}
	info, err := os.Stat(PathsFor(name).Dir)
	if err != nil {
		return fmt.Errorf("no profile called %q: %w", name, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%q is not a profile directory", name)
	}

	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	partial := filepath.Join(root, "."+activeFile+".tmp")
	if err := os.WriteFile(partial, []byte(name+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(partial, filepath.Join(root, activeFile))
}

// Delete removes an inactive profile. The active one is refused: switching first is the
// explicit step that stops the fleet.
func Delete(name string) error {
	if !ValidName(name) {
		return fmt.Errorf("invalid profile name %q", name)
	}
	if active, err := ActiveName(); err == nil && active == name {
		return fmt.Errorf("profile %q is active; switch to another profile before deleting it", name)
	}
	paths := PathsFor(name)
	info, err := os.Stat(paths.Dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%q is not a profile directory", name)
	}
	return os.RemoveAll(paths.Dir)
}

// List returns every profile, including the active flag and the sizes the page shows.
func List() ([]Summary, error) {
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return []Summary{}, nil
	}
	if err != nil {
		return nil, err
	}

	active, _ := ActiveName()
	out := make([]Summary, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !ValidName(entry.Name()) {
			continue
		}

		paths := PathsFor(entry.Name())
		meta, err := LoadMeta(paths)
		if err != nil {
			continue
		}

		size, _ := dirSize(paths.Dir)
		out = append(out, Summary{
			Name:            entry.Name(),
			Active:          entry.Name() == active,
			CreatedAt:       meta.CreatedAt,
			Type:            meta.Kind(),
			LastPlayedAt:    lastPlayedAt(paths, meta.CreatedAt),
			SizeBytes:       size,
			LiveSaves:       countFiles(paths.SavesDir, ".zip"),
			Autosaves:       countFiles(paths.AutosaveDir, ".zip"),
			Mods:            countFiles(paths.ModsDir, ".zip"),
			FactorioVersion: meta.FactorioVersion,
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// lastPlayedAt is the newest moment the profile was touched: the live save or a bundled save,
// with the runtime logs as the fallback for a profile that has been started but not saved.
func lastPlayedAt(paths Paths, fallback time.Time) time.Time {
	newest := fallback
	for _, dir := range []string{paths.SavesDir, paths.AutosaveDir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".zip") {
				continue
			}
			if info, err := entry.Info(); err == nil && info.ModTime().After(newest) {
				newest = info.ModTime()
			}
		}
	}
	if nodes, err := os.ReadDir(paths.RuntimeDir); err == nil {
		for _, node := range nodes {
			if !node.IsDir() {
				continue
			}
			path := filepath.Join(paths.RuntimeDir, node.Name(), "factorio-current.log")
			if info, err := os.Stat(path); err == nil && info.ModTime().After(newest) {
				newest = info.ModTime()
			}
		}
	}
	return newest
}

// ClearActive removes the active pointer. It is used when the active profile is deleted and
// the manager is intentionally left with no profile selected.
func ClearActive() error {
	err := os.Remove(filepath.Join(root, activeFile))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// Rename moves a profile directory and keeps the active pointer and profile.json in step.
func Rename(oldName, newName string) error {
	if !ValidName(oldName) || !ValidName(newName) {
		return fmt.Errorf("a profile name is lowercase letters, digits and hyphens, up to 63 characters")
	}
	if oldName == newName {
		return nil
	}

	oldPaths := PathsFor(oldName)
	newPaths := PathsFor(newName)
	if _, err := os.Stat(oldPaths.Dir); err != nil {
		return err
	}
	if _, err := os.Stat(newPaths.Dir); err == nil {
		return fmt.Errorf("profile %q already exists", newName)
	}

	active, _ := ActiveName()
	if err := os.Rename(oldPaths.Dir, newPaths.Dir); err != nil {
		return err
	}

	meta, err := LoadMeta(newPaths)
	if err != nil {
		return err
	}
	meta.Name = newName
	if err := SaveMeta(newPaths, meta); err != nil {
		return err
	}
	if active == oldName {
		if err := Activate(newName); err != nil {
			return err
		}
	}
	return nil
}

// DeleteActive removes the active profile. The caller must have stopped the fleet; clearing the
// pointer after the directory is gone leaves a manager with no selected profile by design.
func DeleteActive(name string) error {
	if !ValidName(name) {
		return fmt.Errorf("invalid profile name %q", name)
	}
	active, err := ActiveName()
	if err != nil || active != name {
		return fmt.Errorf("profile %q is not the active profile", name)
	}
	paths := PathsFor(name)
	if _, err := os.Stat(paths.Dir); err != nil {
		return err
	}
	if err := os.RemoveAll(paths.Dir); err != nil {
		return err
	}
	return ClearActive()
}

// LoadMeta reads profile.json, falling back to the directory's own creation time.
func LoadMeta(paths Paths) (Meta, error) {
	var meta Meta
	raw, err := os.ReadFile(filepath.Join(paths.Dir, metaFile))
	if err != nil {
		return meta, err
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return meta, err
	}
	if meta.Name == "" {
		meta.Name = paths.Name
	}
	return meta, nil
}

// SaveMeta writes profile.json atomically.
func SaveMeta(paths Paths, meta Meta) error {
	encoded, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	target := filepath.Join(paths.Dir, metaFile)
	partial := target + ".tmp"
	if err := os.WriteFile(partial, encoded, 0o644); err != nil {
		return err
	}
	return os.Rename(partial, target)
}

// SyncRuntime writes the files one instance starts with. The profile is the source; the
// runtime copy only adds what is local to the instance: its install's data directory, its
// write directory and its name.
func SyncRuntime(paths Paths, instance, serverName, installDir string) error {
	if !ValidName(instance) {
		return fmt.Errorf("invalid instance id %q", instance)
	}

	runtime := filepath.Join(paths.RuntimeDir, instance)
	if err := os.MkdirAll(runtime, 0o755); err != nil {
		return err
	}

	link := filepath.Join(runtime, "saves")
	target := filepath.Join("..", "..", "saves")
	if info, err := os.Lstat(link); err == nil {
		if info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("%s exists and is not the saves symlink", link)
		}
		if err := os.Remove(link); err != nil {
			return err
		}
	}
	if err := os.Symlink(target, link); err != nil {
		return fmt.Errorf("could not link %s to %s: %w", link, target, err)
	}

	config := []byte("[general]\nlocale=en\n")
	if raw, err := os.ReadFile(paths.Config); err == nil {
		config = raw
	}
	config = mergePathSection(config, filepath.Join(installDir, "data"), runtime)
	if err := os.WriteFile(filepath.Join(runtime, "config.ini"), config, 0o644); err != nil {
		return err
	}

	settings := map[string]any{}
	if raw, err := os.ReadFile(paths.Settings); err == nil {
		_ = json.Unmarshal(raw, &settings)
	}

	// A fleet owns the pause/autosave rules and each node's listing name. A solo profile is
	// ordinary Factorio: its server-settings.json is already the owner's answer, so the
	// runtime copy must not overwrite it with fleet rules.
	meta, _ := LoadMeta(paths)
	if meta.Kind() == TypeMulti {
		settings["name"] = serverName
		settings["autosave_interval"] = 0
		settings["auto_pause"] = false
		settings["auto_pause_when_players_connect"] = false
		settings["only_admins_can_pause_the_game"] = true
		if _, ok := settings["description"]; !ok {
			settings["description"] = "managed by the fleet manager"
		}
	}
	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(runtime, "server-settings.json"), encoded, 0o644)
}

// mergePathSection replaces the [path] section so the profile's other config values survive
// and the instance's read/write directories are the ones Factorio actually uses.
func mergePathSection(raw []byte, readData, writeData string) []byte {
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines)+4)
	skipping := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			skipping = strings.EqualFold(trimmed, "[path]")
			if skipping {
				continue
			}
		}
		if skipping {
			continue
		}
		out = append(out, line)
	}

	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	out = append(out, "", "[path]", "read-data="+readData, "write-data="+writeData, "")
	return []byte(strings.Join(out, "\n"))
}

func countFiles(dir, suffix string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), suffix) {
			count++
		}
	}
	return count
}

func dirSize(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total, err
}

// ErrNoProfiles is returned by callers that need a profile before one exists.
var ErrNoProfiles = errors.New("no profile is active")
