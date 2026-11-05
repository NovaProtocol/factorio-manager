package api

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
)

// The manager's intent for each server is world state, not process state: a restart of the
// manager must still know that a server was meant to be running. Without this, a crash and an
// intentional stop are indistinguishable after a deploy.
const expectedFile = "expected.json"

func expectedSnapshot() map[string]string {
	expectedMu.RLock()
	defer expectedMu.RUnlock()
	out := make(map[string]string, len(expected))
	for id, value := range expected {
		out[id] = value
	}
	return out
}

func persistExpected() {
	paths := activeProfile()
	if paths.Dir == "" {
		return
	}
	if err := os.MkdirAll(paths.MetaDir, 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(expectedSnapshot(), "", "  ")
	if err != nil {
		return
	}
	if err := os.WriteFile(filepath.Join(paths.MetaDir, expectedFile), raw, 0o644); err != nil {
		log.Printf("expected state: could not persist: %v", err)
	}
}

func loadExpected() {
	paths := activeProfile()
	if paths.Dir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(paths.MetaDir, expectedFile))
	if err != nil {
		return
	}
	var stored map[string]string
	if err := json.Unmarshal(raw, &stored); err != nil {
		log.Printf("expected state: unreadable, ignoring: %v", err)
		return
	}
	expectedMu.Lock()
	expected = stored
	expectedMu.Unlock()
}
