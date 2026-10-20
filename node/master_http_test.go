package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The master's own API: creating an instance is a directory, an API port and a record, and
// deleting it is the reverse. No game is started here -- the master never starts one.
func TestMasterCreatesAndRemovesAnInstance(t *testing.T) {
	root := t.TempDir()
	state := t.TempDir()

	cfg := Config{
		FleetRoot: root, StateDir: state, RCONPass: "x",
		GamePortBase: 41000, RCONPortBase: 51000, APIPortBase: 61000,
	}
	m := NewMaster(cfg)
	server := httptest.NewServer(m.masterMux())
	defer server.Close()

	body := strings.NewReader(`{"id":"bps","name":"Blueprint Simulator"}`)
	response, err := http.Post(server.URL+"/instances", "application/json", body)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("create answered %s", response.Status)
	}

	var created struct {
		ID       string `json:"id"`
		API      string `json:"api"`
		GamePort int    `json:"game_port"`
	}
	if err := json.NewDecoder(response.Body).Decode(&created); err != nil {
		t.Fatalf("create answer: %v", err)
	}
	if created.ID != "bps" || created.API == "" || created.GamePort == 0 {
		t.Fatalf("create answer is incomplete: %+v", created)
	}
	if _, err := os.Stat(filepath.Join(root, "bps", "saves")); err != nil {
		t.Fatalf("instance directories were not made: %v", err)
	}

	// It is in the list, and the record survived.
	list, err := http.Get(server.URL + "/instances")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	defer list.Body.Close()
	var instances []map[string]any
	if err := json.NewDecoder(list.Body).Decode(&instances); err != nil {
		t.Fatalf("list answer: %v", err)
	}
	if len(instances) != 1 || instances[0]["id"] != "bps" {
		t.Fatalf("list is %v", instances)
	}

	request, _ := http.NewRequest(http.MethodDelete, server.URL+"/instances/bps?force=true&purge=true", nil)
	removed, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	defer removed.Body.Close()
	if removed.StatusCode != http.StatusOK {
		t.Fatalf("delete answered %s", removed.Status)
	}
	if _, err := os.Stat(filepath.Join(root, "bps")); !os.IsNotExist(err) {
		t.Fatalf("purge left %s behind", filepath.Join(root, "bps"))
	}
}
