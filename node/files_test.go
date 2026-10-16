package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testNode(t *testing.T) *Node {
	t.Helper()

	dir := t.TempDir()
	cfg := Config{
		Instance:    "nauvis",
		ServerName:  "Nauvis Server",
		GamePort:    34200,
		RCONPort:    27100,
		RCONPass:    "secret",
		FactorioDir: dir,
		CacheDir:    filepath.Join(dir, "cache"),
		StateDir:    filepath.Join(dir, "state"),
		PollEvery:   time.Second,
		LogRingSize: 100,
	}

	return NewNode(cfg)
}

// A path that tries to climb out of its root must land inside it. Cleaning against
// an absolute path is what does it: ".." can only walk back to "/", which is then
// joined under the root.
func TestResolveConfinesToRoot(t *testing.T) {
	node := testNode(t)

	for _, attempt := range []string{
		"../../etc/passwd",
		"/etc/passwd",
		"..%2f..%2fetc%2fpasswd",
		"a/../../../../../root/.ssh/id_ed25519",
	} {
		full, err := node.resolve("saves", attempt)
		if err != nil {
			t.Fatalf("%q was refused outright (%v); it should be contained, not rejected", attempt, err)
		}

		root := node.roots()["saves"]
		if !strings.HasPrefix(full, root+string(os.PathSeparator)) {
			t.Errorf("%q resolved to %q, which is outside %q", attempt, full, root)
		}
	}
}

func TestResolveRefusesUnknownRoot(t *testing.T) {
	node := testNode(t)

	if _, err := node.resolve("secrets", "x"); err == nil {
		t.Fatal("an unknown root was accepted")
	}
}

func TestRemoveRefusesTheRootItself(t *testing.T) {
	node := testNode(t)

	// "" cleans to "/", which joins back to the root: deleting it would take the
	// whole directory, so it has to be refused rather than merely contained.
	if err := node.removeFile("saves", "."); err == nil {
		t.Fatal("removing the root itself was allowed")
	}
}

func TestWriteThenReadRoundTrips(t *testing.T) {
	node := testNode(t)

	want := []byte("a save, honestly")
	if err := node.writeFile("saves", "map.zip", bytes.NewReader(want)); err != nil {
		t.Fatalf("writing failed: %v", err)
	}

	file, _, err := node.readFile("saves", "map.zip")
	if err != nil {
		t.Fatalf("reading failed: %v", err)
	}
	defer file.Close()

	got := make([]byte, len(want))
	if _, err := file.Read(got); err != nil {
		t.Fatalf("reading the bytes failed: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("read back %q, want %q", got, want)
	}
}

// A partial download must never be left where the next read would find it.
func TestWriteLeavesNoPartialBehind(t *testing.T) {
	node := testNode(t)

	if err := node.writeFile("config", "server-settings.json", strings.NewReader("{}")); err != nil {
		t.Fatalf("writing failed: %v", err)
	}

	entries, err := node.listRoot("config", "")
	if err != nil {
		t.Fatalf("listing failed: %v", err)
	}

	for _, entry := range entries {
		if strings.HasSuffix(entry.Name, ".part") {
			t.Errorf("a partial file was left behind: %s", entry.Name)
		}
	}
}

// The header lives inside the archive, and the whole save never has to cross the
// wire to read it.
func TestLevelDataExtractsTheMember(t *testing.T) {
	node := testNode(t)

	if err := os.MkdirAll(filepath.Join(node.dir, "saves"), 0o755); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(node.dir, "saves", "map.zip")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := zip.NewWriter(out)
	entry, err := writer.Create("level.dat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("level-bytes")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}

	reader, err := node.levelData("saves", "map.zip", "level.dat")
	if err != nil {
		t.Fatalf("extracting the member failed: %v", err)
	}
	defer reader.Close()

	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "level-bytes" {
		t.Errorf("read %q, want %q", got, "level-bytes")
	}
}

func TestLevelDataReportsAMissingMember(t *testing.T) {
	node := testNode(t)

	if _, err := node.levelData("saves", "nope.zip", "level.dat"); err == nil {
		t.Fatal("a missing archive was accepted")
	}
}
