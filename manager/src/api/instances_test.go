package api

import (
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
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

func TestTopologyCarriesEveryInstanceAndItsSurfaces(t *testing.T) {
	registry := nodes.NewRegistry([]nodes.Node{
		{
			ID: "nauvis", Name: "Nauvis Server", API: "http://nauvis:8080",
			Address: "192.168.18.74:34197", Kind: "planet",
			Surfaces: []nodes.Surface{{ID: "nauvis", Kind: "planet", Primary: true}},
		},
		{
			ID: "bps", Name: "Blueprint Simulator", Kind: "custom",
			External: true, Address: "10.0.0.5:34197",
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
	surfaces, ok := topology["bps"]["surfaces"].([]nodes.Surface)
	if !ok || len(surfaces) != 2 {
		t.Fatalf("surfaces are %v", topology["bps"]["surfaces"])
	}
	if surfaces[0].ID == "" || surfaces[1].ID == "" {
		t.Fatalf("surface ids did not survive: %v", surfaces)
	}
}
