package factorio

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidVersion(t *testing.T) {
	for _, version := range []string{"2.1.23", "1.1.110", "2.0.77"} {
		if !ValidVersion(version) {
			t.Errorf("%q was refused", version)
		}
	}

	// A version becomes a path and part of a URL, so anything else has to be refused.
	for _, version := range []string{"", "2.1", "latest", "2.1.23/../../etc", "2.1.23 ", "v2.1.23", "2.1.23-2"} {
		if ValidVersion(version) {
			t.Errorf("%q was accepted", version)
		}
	}
}

func TestInstalledNeedsTheGameBinary(t *testing.T) {
	dir := t.TempDir()
	if Installed(dir) {
		t.Fatal("an empty directory was reported as an install")
	}

	binary := filepath.Join(dir, "bin", "x64", "factorio")
	if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
		t.Fatalf("could not prepare the install: %v", err)
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("could not write the binary: %v", err)
	}

	if !Installed(dir) {
		t.Fatal("a directory with the game binary was not reported as an install")
	}
}
