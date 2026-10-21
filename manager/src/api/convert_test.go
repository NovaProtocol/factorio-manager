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

	dir := statePath("mods")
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

func entryNames(files []*zip.File) []string {
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Name)
	}
	return names
}
