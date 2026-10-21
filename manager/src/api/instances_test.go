package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/gorilla/mux"
)

func TestInstancesPersistAndSeedOnce(t *testing.T) {
	withStateDir(t)

	seed := []nodes.Node{{
		ID: "nauvis", Name: "Nauvis Server", API: "http://nauvis:8080",
		Address: "192.168.18.74:34197", Kind: "planet",
		Surfaces: []nodes.Surface{{ID: "nauvis", Kind: "planet", Primary: true}},
	}}

	first := InstancesFromSeed(seed)
	if len(first) != 1 || first[0].ID != "nauvis" {
		t.Fatalf("seed did not load: %+v", first)
	}

	// A runtime addition is what the file is for.
	previous := registry
	defer func() { registry = previous }()

	registry = nodes.NewRegistry(first)
	registry.Add(nodes.Node{
		ID: "bps", Name: "Blueprint Simulator", Kind: "custom",
		External: true, Address: "10.0.0.5:34197", Research: "none",
	})
	saveInstances()

	again := InstancesFromSeed(nil)
	if len(again) != 2 {
		t.Fatalf("reload returned %d instances, want 2: %+v", len(again), again)
	}
	for _, node := range again {
		if node.ID == "bps" {
			if !node.External || node.Address != "10.0.0.5:34197" {
				t.Fatalf("the external instance did not survive the reload: %+v", node)
			}
			return
		}
	}
	t.Fatal("the added instance is missing after reload")
}

// A file written before external instances were held to only a name and an address must not
// keep describing controls the manager cannot use.
func TestAnExternalInstanceIsCleanedWhenTheFleetLoads(t *testing.T) {
	withStateDir(t)

	raw := `[{
		"id": "bps", "name": "Blueprint Simulator", "kind": "custom",
		"external": true, "address": "10.0.0.5:34197",
		"research": "all", "editor": true,
		"surfaces": [{"id": "invented", "primary": true}]
	}]`
	if err := os.WriteFile(statePath(instancesFile), []byte(raw), 0o644); err != nil {
		t.Fatalf("could not write the fleet file: %v", err)
	}

	list := InstancesFromSeed(nil)
	if len(list) != 1 {
		t.Fatalf("loaded %d instances, want 1: %+v", len(list), list)
	}
	node := list[0]
	if node.Research != "" || node.Editor || node.Surfaces != nil {
		t.Fatalf("an external instance kept controls it cannot use: %+v", node)
	}

	// And the cleanup is written back, so it happens once rather than on every boot.
	persisted, err := os.ReadFile(statePath(instancesFile))
	if err != nil {
		t.Fatalf("could not read the fleet file back: %v", err)
	}
	var stored []nodes.Node
	if err := json.Unmarshal(persisted, &stored); err != nil {
		t.Fatalf("the fleet file is unreadable: %v", err)
	}
	if stored[0].Research != "" || stored[0].Editor || stored[0].Surfaces != nil {
		t.Fatalf("the cleaned instance was not written back: %+v", stored[0])
	}
}

func TestCustomResearchIsSinkOnly(t *testing.T) {
	for _, mode := range []string{"", "none", "copy", "all"} {
		got, err := customResearchMode(mode)
		if err != nil {
			t.Fatalf("%q was refused: %v", mode, err)
		}
		if mode == "" && got != "none" {
			t.Fatalf("an empty mode became %q, want none", got)
		}
		if mode != "" && got != mode {
			t.Fatalf("%q became %q", mode, got)
		}
	}

	if _, err := customResearchMode("sync"); err == nil {
		t.Fatal("a custom instance accepted sync, which would let it feed the fleet")
	}
	if _, err := customResearchMode("wat"); err == nil {
		t.Fatal("an unknown research mode was accepted")
	}
}

func TestTopologyCarriesEveryInstanceAndOnlyHostedSurfaces(t *testing.T) {
	registry := nodes.NewRegistry([]nodes.Node{
		{
			ID: "nauvis", Name: "Nauvis Server", API: "http://nauvis:8080",
			Address: "192.168.18.74:34197", Kind: "planet",
			Surfaces: []nodes.Surface{{ID: "nauvis", Kind: "planet", Primary: true}},
		},
		{
			ID: "bps", Name: "Blueprint Simulator", Kind: "custom",
			External: true, Address: "10.0.0.5:34197", Editor: true,
			Surfaces: []nodes.Surface{{ID: "bps-lab"}, {ID: "bps-sandbox"}},
		},
	})

	hosted := registry.Hosted()
	if len(hosted) != 1 || hosted[0].ID != "nauvis" {
		t.Fatalf("hosted returned %+v, want only nauvis", hosted)
	}

	topology := registry.Topology()
	if len(topology) != 2 {
		t.Fatalf("topology has %d entries, want 2", len(topology))
	}
	if got := topology["bps"]["address"]; got != "10.0.0.5:34197" {
		t.Fatalf("external address is %v", got)
	}

	// An external instance is a destination and a map button: the surfaces it owns and the
	// editor its players get are the other machine's business, not something this manager
	// can claim.
	for _, claimed := range []string{"surfaces", "primary", "editor"} {
		if value, ok := topology["bps"][claimed]; ok {
			t.Fatalf("an external instance advertised %s: %v", claimed, value)
		}
	}

	surfaces, ok := topology["nauvis"]["surfaces"].([]nodes.Surface)
	if !ok || len(surfaces) != 1 || surfaces[0].ID != "nauvis" {
		t.Fatalf("a hosted instance lost its surfaces: %v", topology["nauvis"]["surfaces"])
	}
}

// An external instance is what the owner says is at an address. Creating one asks for the
// name (the map button's label) and that address, and nothing else: there is no game here to
// give surfaces or research to.
func TestExternalInstanceNeedsOnlyNameAndAddress(t *testing.T) {
	withStateDir(t)

	previous := registry
	registry = nodes.NewRegistry(nil)
	t.Cleanup(func() { registry = previous })

	body := `{
		"name": "Blueprint Simulator",
		"internal": false,
		"address": "10.0.0.5:34197",
		"research": "all",
		"editor": true,
		"surfaces": [{"id": "invented"}]
	}`
	request := httptest.NewRequest(http.MethodPost, "/api/instances", strings.NewReader(body))
	recorder := httptest.NewRecorder()

	CreateInstanceHandler(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("creating an external instance answered %d: %s", recorder.Code, recorder.Body.String())
	}

	node, known := registry.Get("blueprint-simulator")
	if !known {
		t.Fatal("the external instance was not added")
	}
	if !node.External || node.Address != "10.0.0.5:34197" {
		t.Fatalf("the external instance is %+v", node)
	}
	if node.Research != "" || node.Editor || node.Surfaces != nil {
		t.Fatalf("an external instance kept controls it cannot use: %+v", node)
	}
}

// Turning hosting off is the moment the manager stops owning an instance's game, so whatever
// it held for it while hosted stops being true at the same moment.
func TestMakingAnInstanceExternalDropsItsControls(t *testing.T) {
	withStateDir(t)

	previous := registry
	registry = nodes.NewRegistry([]nodes.Node{{
		ID: "bps", Name: "Blueprint Simulator", Kind: "custom",
		API: "http://bps:8080", Address: "10.0.0.5:34197",
		Research: "all", Editor: true,
		Surfaces: []nodes.Surface{{ID: "bps-lab", Primary: true}},
	}})
	t.Cleanup(func() { registry = previous })

	if err := setStoredSpeed("bps", 3); err != nil {
		t.Fatalf("storing a speed failed: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/instances/bps",
		strings.NewReader(`{"internal":false}`))
	request = mux.SetURLVars(request, map[string]string{"instance": "bps"})
	recorder := httptest.NewRecorder()

	UpdateInstanceHandler(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("making the instance external answered %d: %s", recorder.Code, recorder.Body.String())
	}

	node, _ := registry.Get("bps")
	if !node.External {
		t.Fatalf("the instance is not external: %+v", node)
	}
	if node.Research != "" || node.Editor || node.Surfaces != nil {
		t.Fatalf("an external instance kept controls it cannot use: %+v", node)
	}
	if _, stored := storedSpeedOf("bps"); stored {
		t.Error("a speed was kept for an instance that is no longer hosted")
	}
}
