package api

import "testing"

// A load opens the file each server is told to: the copy from the archive when it is told
// nothing, its own newest when it is told "latest", and the save it names otherwise.
func TestSaveToOpen(t *testing.T) {
	withStateDir(t)

	if got := saveToOpen("nauvis"); got != "nauvis.zip" {
		t.Errorf("a server with no choice opens %q, want %q", got, "nauvis.zip")
	}

	if err := setLoadChoice("aquilo", loadChoiceLatest); err != nil {
		t.Fatalf("setting a choice failed: %v", err)
	}
	if got := saveToOpen("aquilo"); got != "" {
		t.Errorf("a server told to load latest is given %q, want an empty name", got)
	}

	if err := setLoadChoice("aquilo", "aquilo-old.zip"); err != nil {
		t.Fatalf("setting a choice failed: %v", err)
	}
	if got := saveToOpen("aquilo"); got != "aquilo-old.zip" {
		t.Errorf("a server pointed at a save opens %q, want %q", got, "aquilo-old.zip")
	}

	// Going back to the archive is the absence of a choice rather than a third value stored,
	// so a manager that never had a choice and one that had it cleared behave the same way.
	if err := setLoadChoice("aquilo", loadChoiceArchive); err != nil {
		t.Fatalf("clearing a choice failed: %v", err)
	}
	if _, stored := loadChoices()["aquilo"]; stored {
		t.Errorf("the archive was stored as a choice instead of as nothing")
	}
	if got := saveToOpen("aquilo"); got != "aquilo.zip" {
		t.Errorf("a cleared choice opens %q, want %q", got, "aquilo.zip")
	}
}
