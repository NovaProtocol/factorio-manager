package factorio

import (
	"encoding/json"
	"time"
)

// What the game reports about the settings its enabled mods declare.
//
// The dump itself, and the locale files needed to render a setting's label, live
// on the node: they are read from that server's mod archives. The manager keeps the
// shape and the validation, because deciding whether a value is allowed is a
// question about the declaration, not about where the file is.

// SettingDeclaration is what the game reports about one setting: its type, the
// section it belongs to, its default and any bounds. Label and Description are the
// readable forms, which the node has already resolved from the mods' locale files.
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

// SettingsReference is what the game reported, plus the enabled mod set it was
// taken with -- which is what makes staleness detectable.
type SettingsReference struct {
	Mods     []string                      `json:"mods"`
	TakenAt  time.Time                     `json:"taken_at"`
	Settings map[string]SettingDeclaration `json:"settings"`
}

// SettingsReferenceResponse is the node's answer: the reference, whether there is
// one at all, and whether it still describes the mods enabled now.
type SettingsReferenceResponse struct {
	Reference *SettingsReference `json:"reference"`
	Present   bool               `json:"present"`
	Current   bool               `json:"current"`
	Path      string             `json:"path"`
}

// SettingDeclarations is the map a caller validates against, empty when the node
// has no reference yet rather than nil, so a lookup never panics.
func (response *SettingsReferenceResponse) SettingDeclarations() map[string]SettingDeclaration {
	if response == nil || response.Reference == nil {
		return map[string]SettingDeclaration{}
	}
	return response.Reference.Settings
}

// ParseSettingsReference reads the node's answer.
func ParseSettingsReference(raw []byte) (*SettingsReferenceResponse, error) {
	var response SettingsReferenceResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, err
	}
	return &response, nil
}
