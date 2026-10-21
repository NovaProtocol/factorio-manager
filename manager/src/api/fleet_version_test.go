package api

import "testing"

func TestFleetVersionPersists(t *testing.T) {
	withStateDir(t)

	if got := currentFleetVersion(); got != "" {
		t.Fatalf("a fresh manager has version %q", got)
	}

	if err := storeFleetVersion("2.1.23"); err != nil {
		t.Fatalf("could not store the version: %v", err)
	}
	if got := currentFleetVersion(); got != "2.1.23" {
		t.Fatalf("read back %q, want 2.1.23", got)
	}
}
