package api

import (
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// The file the dump writes is handed only to servers the manager's board says are there. A node
// that is gone is skipped without a request, which is what keeps the button independent of it.
func TestHostedForHandoutOnlyUsesTheBoard(t *testing.T) {
	previousRegistry := registry
	registry = nodes.NewRegistry([]nodes.Node{
		{ID: "nauvis", Kind: "planet"},
		{ID: "vulcanus", Kind: "planet"},
	})
	t.Cleanup(func() { registry = previousRegistry })

	boardMu.Lock()
	previousBoard := board
	board = map[string]ServerState{
		"nauvis":   {Node: nodes.Node{ID: "nauvis"}, Reachable: true},
		"vulcanus": {Node: nodes.Node{ID: "vulcanus"}, Reachable: false},
	}
	boardMu.Unlock()
	t.Cleanup(func() {
		boardMu.Lock()
		board = previousBoard
		boardMu.Unlock()
	})

	handout := hostedForHandout()
	if len(handout) != 1 || handout[0].ID != "nauvis" {
		t.Fatalf("handout is %+v, want only the reachable stopped server", handout)
	}
}
