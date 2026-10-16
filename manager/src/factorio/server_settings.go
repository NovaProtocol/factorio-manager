package factorio

import (
	"encoding/json"
	"fmt"
)

// ServerSettingsDefaults reads the game's own server-settings.example.json, which
// is what the settings page shows as each field's default.
//
// The file ships inside a game build, so the manager is handed its contents by the
// node running that build rather than reading a local copy of it.
func ServerSettingsDefaults(raw []byte) (map[string]interface{}, error) {
	var defaults map[string]interface{}
	if err := json.Unmarshal(raw, &defaults); err != nil {
		return nil, fmt.Errorf("could not read the server settings example: %v", err)
	}

	return defaults, nil
}
