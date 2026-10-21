package converter

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func zipWith(t *testing.T, name, body string) []byte {
	t.Helper()

	buffer := &bytes.Buffer{}
	writer := zip.NewWriter(buffer)
	entry, err := writer.Create(name)
	if err != nil {
		t.Fatalf("could not build the archive: %v", err)
	}
	if _, err := entry.Write([]byte(body)); err != nil {
		t.Fatalf("could not build the archive: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("could not close the archive: %v", err)
	}
	return buffer.Bytes()
}

// Factorio refuses a mod whose file name and version disagree, so the name has to come from
// the archive rather than from a constant in the manager.
func TestModFileNameComesFromInfoJSON(t *testing.T) {
	archive := zipWith(t,
		"server-connector-converter_0.1.1/info.json",
		`{"name":"server-connector-converter","version":"0.1.1"}`)

	name, err := modFileName(archive)
	if err != nil {
		t.Fatalf("could not read the name: %v", err)
	}
	if name != "server-connector-converter_0.1.1.zip" {
		t.Fatalf("name is %q", name)
	}
}

func TestModFileNameRejectsAnArchiveWithoutInfoJSON(t *testing.T) {
	archive := zipWith(t, "some-mod_1.0.0/control.lua", "-- nothing")

	if _, err := modFileName(archive); err == nil {
		t.Fatal("an archive with no info.json was accepted")
	}
}

// A conversion writes its log, script output and player data into its own workspace, not into
// the shared install a reference dump also reads from.
func TestGameConfigKeepsWritesInTheWorkspace(t *testing.T) {
	work := t.TempDir()
	game := t.TempDir()

	if err := os.MkdirAll(filepath.Join(work, "config"), 0o755); err != nil {
		t.Fatalf("could not prepare the workspace: %v", err)
	}
	if err := writeGameConfig(work, game); err != nil {
		t.Fatalf("could not write the game config: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(work, "config", "config.ini"))
	if err != nil {
		t.Fatalf("the config was not written: %v", err)
	}

	want := fmt.Sprintf("[path]\nread-data=%s\nwrite-data=%s\n",
		filepath.Join(game, "data"), work)
	if string(raw) != want {
		t.Fatalf("config is\n%s\nwant\n%s", raw, want)
	}
}
