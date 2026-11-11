package api

import (
	"os"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

func TestUniqueConvertedNameAddsNumber(t *testing.T) {
	old := profile.Root()
	profile.SetRoot(t.TempDir())
	t.Cleanup(func() { profile.SetRoot(old) })

	if err := os.MkdirAll(profile.PathsFor("solo_converted").Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := uniqueConvertedName("solo"); got != "solo_converted1" {
		t.Fatalf("uniqueConvertedName = %q, want solo_converted1", got)
	}
	if err := os.MkdirAll(profile.PathsFor("solo_converted1").Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := uniqueConvertedName("solo"); got != "solo_converted2" {
		t.Fatalf("uniqueConvertedName = %q, want solo_converted2", got)
	}
}
