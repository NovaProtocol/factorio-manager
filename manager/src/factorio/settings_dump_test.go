package factorio

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// A dump is worth nothing if the game writes beside the binary: that is the shared install a
// conversion is also using, and the live mod set is not the run's to rewrite.
func TestDumpConfigKeepsWritesInTheWorkspace(t *testing.T) {
	work := t.TempDir()
	game := t.TempDir()

	if err := writeDumpConfig(work, game); err != nil {
		t.Fatalf("could not write the dump's config: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(work, "config.ini"))
	if err != nil {
		t.Fatalf("the config was not written: %v", err)
	}

	want := fmt.Sprintf("[path]\nread-data=%s\nwrite-data=%s\n",
		filepath.Join(game, "data"), work)
	if string(raw) != want {
		t.Fatalf("config is\n%s\nwant\n%s", raw, want)
	}
}

// The run's mod directory starts as a complete copy, because mod-list.json decides what the
// game loads and mod-settings.dat is where the values already chosen live.
func TestCopyModsTakesTheWholeSet(t *testing.T) {
	from := t.TempDir()

	files := map[string]string{
		"mod-list.json":          `{"mods":[{"name":"some-mod","enabled":true}]}`,
		"mod-settings.dat":       "previously chosen settings",
		"some-mod_1.0.0.zip":     "the mod",
		"unpacked-mod/info.json": `{"name":"unpacked-mod","version":"1.0.0"}`,
	}

	for name, body := range files {
		path := filepath.Join(from, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("could not prepare %s: %v", name, err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("could not write %s: %v", name, err)
		}
	}

	to := filepath.Join(t.TempDir(), "mods")
	if err := copyMods(from, to); err != nil {
		t.Fatalf("copying the mod set failed: %v", err)
	}

	for name, want := range files {
		raw, err := os.ReadFile(filepath.Join(to, name))
		if err != nil {
			t.Fatalf("%s was not copied: %v", name, err)
		}
		if string(raw) != want {
			t.Fatalf("%s came out as %q, want %q", name, raw, want)
		}
	}
}
