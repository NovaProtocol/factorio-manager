package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// The body map is the one fleet fact no server can derive: every save holds a copy of a
// player's character, so "this world has a character" is true on several servers at once.
// The manager's answer is the only one, which means it has to survive a manager restart.
const bodiesFile = "bodies.json"

var bodiesOnce sync.Once

// ensureBodies reads the stored map once. A missing or unreadable file is not an error:
// the fleet simply starts with no bodies recorded and the join default takes over.
func ensureBodies() {
	bodiesOnce.Do(func() {
		raw, err := os.ReadFile(profileMetaPath(bodiesFile))
		if err != nil {
			return
		}
		var stored map[string]string
		if json.Unmarshal(raw, &stored) != nil {
			return
		}
		bodyMu.Lock()
		defer bodyMu.Unlock()
		for player, server := range stored {
			if player != "" && server != "" {
				body[player] = server
			}
		}
	})
}

// saveBodies writes the map atomically. It is called after every change rather than on
// shutdown, because a container can be recreated without a shutdown.
func saveBodies() {
	bodyMu.RLock()
	stored := make(map[string]string, len(body))
	for player, server := range body {
		if player != "" && server != "" {
			stored[player] = server
		}
	}
	bodyMu.RUnlock()

	encoded, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return
	}

	path := profileMetaPath(bodiesFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}
