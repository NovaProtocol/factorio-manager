package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// What the game itself reports about every setting the enabled mods declare.
//
// It comes from running the game with --dump-data, which executes the mods'
// settings.lua in the game's own Lua, so nothing here reimplements or guesses at
// Lua. That dump is a process run against this node's own mods directory, which is
// why the whole thing lives here rather than in the manager.

// SettingDeclaration is what the game reports about one setting: its type, the
// section it belongs to, its default and any bounds.
type SettingDeclaration struct {
	// Mod is the mod the setting came from, worked out from whose locale file
	// named it, since the dump does not attribute settings to mods.
	Mod                  string      `json:"mod,omitempty"`
	Type                 string      `json:"type"`
	SettingType          string      `json:"setting_type,omitempty"`
	Default              interface{} `json:"default_value,omitempty"`
	AllowedValues        interface{} `json:"allowed_values,omitempty"`
	Minimum              interface{} `json:"minimum_value,omitempty"`
	Maximum              interface{} `json:"maximum_value,omitempty"`
	Order                string      `json:"order,omitempty"`
	LocalisedName        interface{} `json:"localised_name,omitempty"`
	LocalisedDescription interface{} `json:"localised_description,omitempty"`

	// Label and Description are the readable forms, resolved from the mods' locale
	// files where the dump gave a translation key rather than text.
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
}

// SettingsReference is what the game reports about every setting, plus the enabled
// mod set it was taken with -- which is what makes staleness detectable: a change
// to the set means the reference no longer describes this server.
type SettingsReference struct {
	Mods     []string                      `json:"mods"`
	TakenAt  time.Time                     `json:"taken_at"`
	Settings map[string]SettingDeclaration `json:"settings"`
}

func (n *Node) referencePath() string {
	return filepath.Join(n.stateDir, "mod-settings-reference.json")
}

// enabledModSet is the sorted list of mods the game would load right now.
func (n *Node) enabledModSet() []string {
	list, err := readModList(n.modList())
	if err != nil {
		return nil
	}

	set := []string{}
	for _, mod := range list.Mods {
		if mod.Enabled {
			set = append(set, mod.Name)
		}
	}
	sort.Strings(set)

	// The installed files matter too: a mod can be updated in place under the same
	// name with a new version.
	entries, err := os.ReadDir(n.modsDir())
	if err == nil {
		files := []string{}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".zip") {
				files = append(files, "file:"+entry.Name())
			}
		}
		sort.Strings(files)
		set = append(set, files...)
	}

	return set
}

func (n *Node) loadSettingsReference() *SettingsReference {
	raw, err := os.ReadFile(n.referencePath())
	if err != nil {
		return nil
	}

	var reference SettingsReference
	if err := json.Unmarshal(raw, &reference); err != nil {
		log.Printf("[%s] ignoring an unreadable settings reference: %v", n.instance, err)
		return nil
	}

	return &reference
}

// referenceCurrent reports whether a reference describes the mods enabled now.
func (n *Node) referenceCurrent(reference *SettingsReference) bool {
	if reference == nil {
		return false
	}

	current := n.enabledModSet()
	if len(current) != len(reference.Mods) {
		return false
	}
	for i := range current {
		if current[i] != reference.Mods[i] {
			return false
		}
	}
	return true
}

// dumpSettingsReference runs the game with --dump-data and caches what it
// reports. Must be called from the loop: the game takes an exclusive lock on its
// own directory, so it cannot run while the server is up, and it is a process.
func (n *Node) dumpSettingsReference() (*SettingsReference, error) {
	if n.processRunning() {
		return nil, fmt.Errorf("stop the server first: the game locks its directory while dumping")
	}

	if err := n.ensureInstalled(n.installedVersion()); err != nil {
		return nil, err
	}

	command := exec.Command(n.binary(), "--dump-data")
	command.Dir = n.dir
	output, err := command.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("the game could not dump its data: %v (%s)", err, strings.TrimSpace(string(output)))
	}

	dumpPath := filepath.Join(n.dir, "script-output", "mod-settings-dump.json")
	raw, err := os.ReadFile(dumpPath)
	if err != nil {
		return nil, fmt.Errorf("the game produced no settings dump at %s: %v", dumpPath, err)
	}

	reference, err := parseSettingsDump(raw)
	if err != nil {
		return nil, err
	}

	// Most mods do not set localised_name at all, so the game falls back to its own
	// convention: the "mod-setting-name" section of the mod's locale, keyed by the
	// setting's name, with "mod-setting-description" the same for the description.
	// Without these a setting would show as its raw name.
	texts := n.loadLocaleTexts("en")
	for name, declaration := range reference.Settings {
		label := renderLocalised(declaration.LocalisedName, texts.Texts)
		if label == "" {
			label = texts.Texts["mod-setting-name."+name]
		}
		declaration.Label = stripRichText(label)

		description := renderLocalised(declaration.LocalisedDescription, texts.Texts)
		if description == "" {
			description = texts.Texts["mod-setting-description."+name]
		}
		declaration.Description = stripRichText(description)

		// The locale key that named the setting lives inside the mod that wrote it,
		// so that is what identifies its owner.
		declaration.Mod = texts.Mods["mod-setting-name."+name]
		if declaration.Mod == "" {
			declaration.Mod = texts.Mods["mod-setting-description."+name]
		}

		reference.Settings[name] = declaration
	}

	reference.Mods = n.enabledModSet()
	reference.TakenAt = time.Now()

	encoded, err := json.MarshalIndent(reference, "", "  ")
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(n.stateDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(n.referencePath(), encoded, 0o644); err != nil {
		return nil, fmt.Errorf("could not cache the reference: %v", err)
	}

	log.Printf("[%s] settings reference taken: %d settings from %d enabled mods",
		n.instance, len(reference.Settings), len(reference.Mods))

	return reference, nil
}

// parseSettingsDump reads the file the game writes: one object per setting type,
// each holding its settings by name.
func parseSettingsDump(raw []byte) (*SettingsReference, error) {
	var byType map[string]map[string]SettingDeclaration
	if err := json.Unmarshal(raw, &byType); err != nil {
		return nil, fmt.Errorf("could not read the settings dump: %v", err)
	}

	reference := &SettingsReference{Settings: map[string]SettingDeclaration{}}

	for _, settings := range byType {
		for name, declaration := range settings {
			// The dump repeats the name and type inside each entry, so nothing is
			// lost by keying them by name.
			reference.Settings[name] = declaration
		}
	}

	return reference, nil
}
