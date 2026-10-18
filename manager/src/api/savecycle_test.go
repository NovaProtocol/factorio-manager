package api

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// The archive check is what stands between a truncated file and a world that looks saved: it has
// to pass a whole archive, and it has to fail one that is missing a planet or has a damaged entry.
func TestVerifyArchive(t *testing.T) {
	dir := t.TempDir()
	whole := filepath.Join(dir, "whole.zip")
	damaged := filepath.Join(dir, "damaged.zip")

	write := func(path string, bodies map[string]string) {
		t.Helper()

		file, err := os.Create(path)
		if err != nil {
			t.Fatalf("could not create %s: %v", path, err)
		}
		archive := zip.NewWriter(file)
		for name, body := range bodies {
			entry, err := archive.Create(name)
			if err != nil {
				t.Fatalf("could not add %s: %v", name, err)
			}
			if _, err := entry.Write([]byte(body)); err != nil {
				t.Fatalf("could not write %s: %v", name, err)
			}
		}
		if err := archive.Close(); err != nil {
			t.Fatalf("could not close %s: %v", path, err)
		}
		file.Close()
	}

	write(whole, map[string]string{
		"fleet.json": `{"created_at":"2026-10-18T00:00:00Z"}`,
		"nauvis.zip": "save bytes for nauvis",
		"aquilo.zip": "save bytes for aquilo",
	})

	expected := []string{"fleet.json", "nauvis.zip", "aquilo.zip"}

	if err := verifyArchive(whole, expected); err != nil {
		t.Errorf("a whole archive was refused: %v", err)
	}

	// A planet that is not in it: five servers come back and the sixth stays where it is.
	if err := verifyArchive(whole, []string{"fleet.json", "nauvis.zip", "aquilo.zip", "gleba.zip"}); err == nil {
		t.Errorf("an archive missing a server was accepted")
	}

	// A byte changed inside an entry's own bytes: the CRC is what says so, and reading an entry to
	// its end is what checks it.
	reader, err := zip.OpenReader(whole)
	if err != nil {
		t.Fatalf("could not reopen the archive: %v", err)
	}
	offset, err := reader.File[0].DataOffset()
	reader.Close()
	if err != nil {
		t.Fatalf("could not find the first entry's bytes: %v", err)
	}

	damagedBytes, err := os.ReadFile(whole)
	if err != nil {
		t.Fatalf("could not read the archive: %v", err)
	}
	damagedBytes[offset+2] ^= 0xff

	if err := os.WriteFile(damaged, damagedBytes, 0o644); err != nil {
		t.Fatalf("could not write the damaged archive: %v", err)
	}

	if err := verifyArchive(damaged, expected); err == nil {
		t.Errorf("an archive with a damaged entry was accepted")
	}

	// And one that stopped halfway, which is what a copy between hosts leaves behind.
	cut := filepath.Join(dir, "cut.zip")
	if err := os.WriteFile(cut, damagedBytes[:len(damagedBytes)-400], 0o644); err != nil {
		t.Fatalf("could not write the truncated archive: %v", err)
	}

	if err := verifyArchive(cut, expected); err == nil {
		t.Errorf("a truncated archive was accepted")
	}
}
