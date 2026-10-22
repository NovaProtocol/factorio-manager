package api

import (
	"sync"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

func withBody(t *testing.T, stored map[string]string) {
	t.Helper()
	withStateDir(t)
	bodyMu.Lock()
	previous := body
	body = stored
	bodyMu.Unlock()
	t.Cleanup(func() {
		bodyMu.Lock()
		body = previous
		bodyMu.Unlock()
		bodiesOnce = sync.Once{}
	})
}

// A viewer's character in a save is a copy, not their body. The manager's recorded body
// must survive a poll that sees it, or every planet its owner visits claims them.
func TestViewerCopyDoesNotMoveBody(t *testing.T) {
	withBody(t, map[string]string{"ProjectAlpha": "nauvis"})

	noteBodies("vulcanus", &nodes.Telemetry{
		Bodies: []string{"ProjectAlpha"},
		Players: []nodes.Player{{
			Name:    "ProjectAlpha",
			Viewing: true,
			HasBody: true,
		}},
	})

	if got := bodySnapshot()["ProjectAlpha"]; got != "nauvis" {
		t.Fatalf("a viewer's copy moved the body to %q, want nauvis", got)
	}
}

// A body found in a save fills in an unknown player, but it cannot outrank a body the
// manager already placed: several servers hold copies of the same character.
func TestSaveCopyOnlyFillsUnknownBody(t *testing.T) {
	withBody(t, map[string]string{"ProjectAlpha": "nauvis"})

	noteBodies("fulgora", &nodes.Telemetry{Bodies: []string{"ProjectAlpha"}})

	if got := bodySnapshot()["ProjectAlpha"]; got != "nauvis" {
		t.Fatalf("a save copy moved the body to %q, want nauvis", got)
	}
}

func TestUnknownBodyIsFilledFromSave(t *testing.T) {
	withBody(t, map[string]string{})

	noteBodies("gleba", &nodes.Telemetry{Bodies: []string{"NewPlayer"}})

	if got := bodySnapshot()["NewPlayer"]; got != "gleba" {
		t.Fatalf("a new player's body was not taken from the save: %q", got)
	}
}

func TestBodyMapSurvivesRestart(t *testing.T) {
	withBody(t, map[string]string{"ProjectAlpha": "nauvis"})
	saveBodies()

	bodyMu.Lock()
	body = map[string]string{}
	bodyMu.Unlock()
	bodiesOnce = sync.Once{}

	ensureBodies()

	if got := bodySnapshot()["ProjectAlpha"]; got != "nauvis" {
		t.Fatalf("body map did not reload: %q, want nauvis", got)
	}
}
