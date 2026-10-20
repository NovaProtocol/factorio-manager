package main

import (
	"strings"
	"testing"
)

func TestMasterSeedsAllocatesAndPersists(t *testing.T) {
	root := t.TempDir()
	state := t.TempDir()

	cfg := Config{
		FleetRoot: root, StateDir: state,
		GamePortBase: 40000, RCONPortBase: 50000, APIPortBase: 60000,
		InstancesJSON: `[{"id":"nauvis","name":"Nauvis Server"},{"id":"gleba","name":"Gleba Server"}]`,
	}

	m := NewMaster(cfg)
	if len(m.records) != 2 {
		t.Fatalf("seeded %d instances, want 2", len(m.records))
	}

	seen := map[int]bool{}
	for _, record := range m.records {
		for _, port := range []int{record.GamePort, record.RCONPort, record.APIPort} {
			if port == 0 {
				t.Fatalf("%s has an unallocated port: %+v", record.ID, record)
			}
			if seen[port] {
				t.Fatalf("port %d is used twice", port)
			}
			seen[port] = true
		}
	}

	// The file is the source after the first start.
	again := NewMaster(Config{
		FleetRoot: root, StateDir: state,
		GamePortBase: 40000, RCONPortBase: 50000, APIPortBase: 60000,
	})
	if len(again.records) != 2 {
		t.Fatalf("reload returned %d instances, want 2", len(again.records))
	}

	// A new instance must not reuse a port the fleet already holds.
	record := &instanceRecord{ID: "bps", Name: "Blueprint Simulator"}
	again.fillPorts([]*instanceRecord{record})
	if record.GamePort == 0 || record.RCONPort == 0 || record.APIPort == 0 {
		t.Fatalf("no ports allocated: %+v", record)
	}
	for _, existing := range again.records {
		for _, port := range []int{existing.GamePort, existing.RCONPort, existing.APIPort} {
			if port == record.GamePort || port == record.RCONPort || port == record.APIPort {
				t.Fatalf("new instance %+v reuses an existing port %d", record, port)
			}
		}
	}
}

func TestInstanceConfigLivesUnderTheFleetRoot(t *testing.T) {
	root := t.TempDir()
	cfg := Config{
		FleetRoot: root, StateDir: t.TempDir(), RCONPass: "x",
		GamePortBase: 40000, RCONPortBase: 50000, APIPortBase: 60000,
	}

	m := NewMaster(cfg)
	record := &instanceRecord{ID: "bps", Name: "Blueprint Simulator"}
	m.fillPorts([]*instanceRecord{record})

	instance := m.instanceConfig(record)
	if !strings.HasPrefix(instance.FactorioDir, root) {
		t.Fatalf("instance dir %q is outside %q", instance.FactorioDir, root)
	}
	if instance.Instance != "bps" || instance.ServerName != "Blueprint Simulator" {
		t.Fatalf("identity was not carried: %+v", instance)
	}
	if instance.GamePort != record.GamePort || instance.RCONPort != record.RCONPort {
		t.Fatalf("ports were not carried: %+v", instance)
	}
	if instance.Autostart {
		t.Fatal("a master instance must not start itself")
	}
}
