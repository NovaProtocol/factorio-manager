package api

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// The manager owns the fleet's mod set, so a conversion has to run from what it holds even when
// there is no node left to seed it from. The node is a bootstrap, not a dependency.
func TestFleetModArchiveNeedsNoNode(t *testing.T) {
	withStateDir(t)

	previous := registry
	registry = nodes.NewRegistry(nil)
	t.Cleanup(func() { registry = previous })

	dir := activeProfile().ModsDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("could not make the manager's mods directory: %v", err)
	}

	// Only the connector: that is what "not seeded" means, so this takes the path that asks
	// a node -- and there is none.
	name := fmt.Sprintf("%s_%s.zip", connectorMod, connectorVersion)
	if err := os.WriteFile(filepath.Join(dir, name), []byte("the connector"), 0o644); err != nil {
		t.Fatalf("could not write the connector: %v", err)
	}

	raw, err := fleetModArchive()
	if err != nil {
		t.Fatalf("the archive failed without a node: %v", err)
	}

	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("the archive is not a zip: %v", err)
	}
	if len(reader.File) != 1 || reader.File[0].Name != name {
		t.Fatalf("the archive holds %v, want just %s", entryNames(reader.File), name)
	}
}

// A converted archive carries the core worlds it converted, an internal custom instance's
// own save unchanged, and the fleet facts that say which entry is which world.
func TestConvertedArchiveCarriesCustomWorldsAndFacts(t *testing.T) {
	withStateDir(t)

	servers := []nodes.Node{
		{ID: "nauvis", Name: "Nauvis Server", Kind: "planet", Surfaces: []nodes.Surface{{ID: "nauvis", Kind: "planet"}}},
		{ID: "sandbox", Name: "Sandbox", Kind: "custom", Surfaces: []nodes.Surface{{ID: "Main", Primary: true}}},
	}

	path, err := writeConvertedArchive("test",
		map[string][]byte{"nauvis": []byte("core")},
		nil,
		map[string][]byte{"sandbox": []byte("custom")},
		servers)
	if err != nil {
		t.Fatalf("could not write the archive: %v", err)
	}

	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("could not open the archive: %v", err)
	}
	defer archive.Close()

	names := map[string]bool{}
	for _, file := range archive.File {
		names[file.Name] = true
	}
	for _, want := range []string{"nauvis.zip", "sandbox.zip", "fleet.json", "metadata.json"} {
		if !names[want] {
			t.Fatalf("%s is missing from %v", want, names)
		}
	}

	facts := readFleetFacts(archive.File)
	if facts == nil {
		t.Fatal("the archive carries no fleet.json")
	}
	if len(facts.Worlds) != 2 {
		t.Fatalf("worlds are %+v", facts.Worlds)
	}

	byID := map[string]fleetWorld{}
	for _, world := range facts.Worlds {
		byID[world.ID] = world
	}
	if byID["sandbox"].Entry != "sandbox.zip" || byID["sandbox"].Kind != "custom" {
		t.Fatalf("sandbox world is %+v", byID["sandbox"])
	}
	if len(byID["sandbox"].Surfaces) != 1 || byID["sandbox"].Surfaces[0] != "Main" {
		t.Fatalf("sandbox surfaces are %+v", byID["sandbox"].Surfaces)
	}
}

func entryNames(files []*zip.File) []string {
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Name)
	}
	return names
}
