package factorio

import (
	"encoding/json"
	"fmt"
	"time"
)

// What the game reports about the settings its enabled mods declare.
//
// It comes from running the game with --dump-data, which executes every enabled mod's
// settings.lua in the game's own Lua. Nothing here reimplements or guesses at Lua: the dump is
// the game's own answer, and everything around it is about where it was taken and whether it
// still describes the mods that are enabled now.

// SettingDeclaration is what the game reports about one setting: its type, the section it
// belongs to, its default and any bounds. Label and Description are the readable forms, worked
// out from the mods' locale files, and Mod is whose setting it is -- the dump says neither.
type SettingDeclaration struct {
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
	Label                string      `json:"label,omitempty"`
	Description          string      `json:"description,omitempty"`
}

// SettingsReference is what the game reported, plus the enabled mod set it was taken with --
// which is what makes staleness detectable: a change to the set means the reference no longer
// describes the mods the fleet runs.
type SettingsReference struct {
	Mods     []string                      `json:"mods"`
	TakenAt  time.Time                     `json:"taken_at"`
	Settings map[string]SettingDeclaration `json:"settings"`
}

// SettingsReferenceResponse is the answer the interface is given: the reference, whether there
// is one at all, and whether it still describes the mods enabled now.
type SettingsReferenceResponse struct {
	Reference *SettingsReference `json:"reference"`
	Present   bool               `json:"present"`
	Current   bool               `json:"current"`
	Path      string             `json:"path"`
}

// ParseSettingsDump reads the file the game writes: one object per setting type, each holding
// its settings by name.
func ParseSettingsDump(raw []byte) (*SettingsReference, error) {
	var byType map[string]map[string]SettingDeclaration
	if err := json.Unmarshal(raw, &byType); err != nil {
		return nil, fmt.Errorf("could not read the settings dump: %v", err)
	}

	reference := &SettingsReference{Settings: map[string]SettingDeclaration{}}

	for _, settings := range byType {
		for name, declaration := range settings {
			// The dump repeats the name and type inside each entry, so nothing is lost by
			// keying them by name.
			reference.Settings[name] = declaration
		}
	}

	return reference, nil
}

// SettingDeclarations is the map a caller validates against, empty when there is no reference
// yet rather than nil, so a lookup never panics.
func (response *SettingsReferenceResponse) SettingDeclarations() map[string]SettingDeclaration {
	if response == nil || response.Reference == nil {
		return map[string]SettingDeclaration{}
	}
	return response.Reference.Settings
}
