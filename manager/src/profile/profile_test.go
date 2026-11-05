package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func withRoot(t *testing.T) string {
	t.Helper()
	previous := Root()
	root := t.TempDir()
	SetRoot(root)
	t.Cleanup(func() { SetRoot(previous) })
	return root
}

func TestCreateListActivateDelete(t *testing.T) {
	withRoot(t)

	paths, err := Create("first", Defaults{Config: []byte("[general]\nlocale=en\n")})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, path := range []string{
		paths.Dir, paths.ModsDir, paths.SavesDir, paths.AutosaveDir,
		paths.RuntimeDir, paths.MetaDir, paths.Config, paths.Settings,
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s was not created: %v", path, err)
		}
	}

	if err := Activate("first"); err != nil {
		t.Fatalf("activate: %v", err)
	}
	active, err := Active()
	if err != nil || active.Name != "first" {
		t.Fatalf("active is %+v, %v", active, err)
	}

	list, err := List()
	if err != nil || len(list) != 1 || !list[0].Active {
		t.Fatalf("list is %+v, %v", list, err)
	}

	if err := Delete("first"); err == nil {
		t.Fatal("the active profile was deleted")
	}

	second, err := Create("second", Defaults{})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	if err := Activate("second"); err != nil {
		t.Fatalf("activate second: %v", err)
	}
	if err := Delete("first"); err != nil {
		t.Fatalf("delete inactive: %v", err)
	}
	if _, err := os.Stat(paths.Dir); !os.IsNotExist(err) {
		t.Fatal("the deleted profile is still there")
	}
	if _, err := os.Stat(second.Dir); err != nil {
		t.Fatal("deleting one profile removed another")
	}
}

func TestNamesCannotEscapeTheRoot(t *testing.T) {
	withRoot(t)

	for _, name := range []string{"../escape", "a/b", ".", "..", "UPPER", ""} {
		if _, err := Create(name, Defaults{}); err == nil {
			t.Fatalf("%q was accepted", name)
		}
	}
}

func TestSyncRuntimeMergesPathsAndForcesAutosaveOff(t *testing.T) {
	withRoot(t)

	paths, err := Create("runtime", Defaults{
		Config:         []byte("[general]\nlocale=en\n\n[path]\nread-data=/old\nwrite-data=/old\n"),
		ServerSettings: []byte(`{"name":"old","autosave_interval":10,"auto_pause":true}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := SyncRuntime(paths, "nauvis", "Nauvis Server", "/fleet/nauvis"); err != nil {
		t.Fatalf("sync: %v", err)
	}

	runtime := filepath.Join(paths.RuntimeDir, "nauvis")
	config, err := os.ReadFile(filepath.Join(runtime, "config.ini"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(config)
	if strings.Count(text, "[path]") != 1 {
		t.Fatalf("the path section was duplicated:\n%s", text)
	}
	if !strings.Contains(text, "read-data=/fleet/nauvis/data") ||
		!strings.Contains(text, "write-data="+runtime) {
		t.Fatalf("the runtime paths are wrong:\n%s", text)
	}

	settings, err := os.ReadFile(filepath.Join(runtime, "server-settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"name": "Nauvis Server"`, `"autosave_interval": 0`, `"auto_pause": false`} {
		if !strings.Contains(string(settings), want) {
			t.Fatalf("settings missing %s:\n%s", want, settings)
		}
	}

	link := filepath.Join(runtime, "saves")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("saves is not a symlink: %v", err)
	}
	if target != filepath.Join("..", "..", "saves") {
		t.Fatalf("saves points at %q", target)
	}
}

func TestEnsureActiveCreatesDefault(t *testing.T) {
	withRoot(t)

	paths, err := EnsureActive(Defaults{})
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if paths.Name != "default" {
		t.Fatalf("created %q, want default", paths.Name)
	}
	if _, err := Active(); err != nil {
		t.Fatalf("default is not active: %v", err)
	}
}
