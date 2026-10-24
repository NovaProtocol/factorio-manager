package node

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testModZip(t *testing.T, info string) []byte {
	t.Helper()

	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entry, err := writer.Create("info.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(info)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// The file name is not evidence. A 0.36.19 archive used to arrive at the 0.36.20
// name through the manager's old fallback; the node accepted it because the path
// existed, and Factorio loaded the info.json inside. It must be rejected and
// refetched instead.
func TestApplyModsRejectsMislabeledArchive(t *testing.T) {
	node := testNode(t)

	dir := node.modsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(dir, "server-connector-mod_0.36.21.zip")
	if err := os.WriteFile(target, testModZip(t, `{"name":"server-connector-mod","version":"0.36.19"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	installed, err := node.applyMods([]Mod{{Name: "server-connector-mod", Version: "0.36.21"}})
	if err == nil {
		t.Fatal("a mislabeled archive was accepted")
	}
	if len(installed) != 0 {
		t.Errorf("a mislabeled archive was counted as installed: %v", installed)
	}
	if !strings.Contains(err.Error(), "server-connector-mod 0.36.21") {
		t.Errorf("the refusal did not name the wanted build: %v", err)
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Errorf("the mislabeled archive was left at %s", target)
	}
}

func TestSameMods(t *testing.T) {
	base := []Mod{
		{Name: "server-connector-mod", Version: "0.36.21", URL: "a"},
		{Name: "other", Version: "1.0.0"},
	}

	if !sameMods(base, []Mod{
		{Name: "other", Version: "1.0.0"},
		{Name: "server-connector-mod", Version: "0.36.21", URL: "b"},
	}) {
		t.Error("the same builds in a different order were treated as a change")
	}

	if sameMods(base, []Mod{
		{Name: "other", Version: "1.0.0"},
		{Name: "server-connector-mod", Version: "0.36.20"},
	}) {
		t.Error("a version change was not noticed")
	}

	if sameMods(base, base[:1]) {
		t.Error("a missing mod was not noticed")
	}
}
