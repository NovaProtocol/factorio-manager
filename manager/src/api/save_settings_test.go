package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/gorilla/mux"
)

func TestSaveConflictsFindMissingCustomWorldAndSurface(t *testing.T) {
	previous := registry
	registry = nodes.NewRegistry([]nodes.Node{{
		ID: "sandbox", Name: "Sandbox", Kind: "custom",
		Surfaces: []nodes.Surface{{ID: "Main", Primary: true}},
	}})
	t.Cleanup(func() { registry = previous })

	facts := &fleetFacts{Topology: []nodes.Node{
		{ID: "sandbox", Name: "Sandbox", Kind: "custom", Surfaces: []nodes.Surface{
			{ID: "Main"}, {ID: "Range"},
		}},
		{ID: "lost", Name: "Lost World", Kind: "custom", Surfaces: []nodes.Surface{{ID: "Main"}}},
	}}

	conflicts := saveConflicts(facts)
	if len(conflicts) != 2 {
		t.Fatalf("got %d conflicts, want 2: %+v", len(conflicts), conflicts)
	}
	if conflicts[0].Kind != "surface" || conflicts[0].Surface != "Range" {
		t.Fatalf("first conflict is %+v, want the missing surface", conflicts[0])
	}
	if conflicts[1].Kind != "world" || conflicts[1].ID != "lost" {
		t.Fatalf("second conflict is %+v, want the missing world", conflicts[1])
	}
}

// The manager holds the exact archives, so that is what a node is given -- including mods
// somebody uploaded by hand, which have no portal address.
func TestManagerModURLPrefersTheLocalArchive(t *testing.T) {
	withStateDir(t)

	name := "some-mod_1.2.3.zip"
	if err := os.MkdirAll(activeProfile().ModsDir, 0o755); err != nil {
		t.Fatalf("could not make the mods directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(activeProfile().ModsDir, name), []byte("zip"), 0o644); err != nil {
		t.Fatalf("could not write the mod: %v", err)
	}

	url := managerModURL(FleetMod{Name: "some-mod", Version: "1.2.3"})
	if url != managerInternalURL+"/"+name {
		t.Fatalf("url is %q", url)
	}
}

func TestInternalModFileServesOnlyZipFiles(t *testing.T) {
	withStateDir(t)

	if err := os.MkdirAll(activeProfile().ModsDir, 0o755); err != nil {
		t.Fatalf("could not make the mods directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(activeProfile().ModsDir, "some-mod_1.2.3.zip"), []byte("the mod"), 0o644); err != nil {
		t.Fatalf("could not write the mod: %v", err)
	}

	served := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/internal/mods/some-mod_1.2.3.zip", nil)
	request = mux.SetURLVars(request, map[string]string{"file": "some-mod_1.2.3.zip"})
	InternalModFile(served, request)

	if served.Code != http.StatusOK || strings.TrimSpace(served.Body.String()) != "the mod" {
		t.Fatalf("served %d %q", served.Code, served.Body.String())
	}

	refused := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/internal/mods/mod-list.json", nil)
	request = mux.SetURLVars(request, map[string]string{"file": "mod-list.json"})
	InternalModFile(refused, request)
	if refused.Code != http.StatusNotFound {
		t.Fatalf("a non-zip was served with %d", refused.Code)
	}
}
