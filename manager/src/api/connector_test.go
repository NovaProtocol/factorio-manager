package api

import (
	"testing"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

func resetConnectorStartup(t *testing.T) {
	t.Helper()
	endConnectorStartup()
	t.Cleanup(func() {
		endConnectorStartup()
	})
}

func TestConnectorStartupBarrierAllReady(t *testing.T) {
	resetConnectorStartup(t)
	beginConnectorStartup([]nodes.Node{{ID: "nauvis"}, {ID: "space"}})
	if !connectorStartupActive() {
		t.Fatal("startup barrier is not active")
	}
	handleConnectorReady("nauvis", "planet", connectorVersion, 2, "boot")
	handleConnectorReady("space", "space", connectorVersion, 2, "boot")

	done := make(chan struct{})
	go func() {
		awaitConnectorStartup(2 * time.Second)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("barrier did not return when every instance was ready")
	}
}

func TestConnectorStartupBarrierTimesOut(t *testing.T) {
	resetConnectorStartup(t)
	beginConnectorStartup([]nodes.Node{{ID: "nauvis"}, {ID: "space"}})
	handleConnectorReady("nauvis", "planet", connectorVersion, 2, "boot")

	start := time.Now()
	awaitConnectorStartup(60 * time.Millisecond)
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond {
		t.Fatalf("barrier returned before its timeout: %s", elapsed)
	}
}

func TestConnectorStartupGateRecordsOnly(t *testing.T) {
	resetConnectorStartup(t)
	connectorMu.Lock()
	delete(connectorStates, "nauvis")
	connectorMu.Unlock()
	t.Cleanup(func() {
		connectorMu.Lock()
		delete(connectorStates, "nauvis")
		connectorMu.Unlock()
	})

	beginConnectorStartup([]nodes.Node{{ID: "nauvis"}})
	handleConnectorState(connectorState{
		Planet: "nauvis",
		Role:   "planet",
		Exists: true,
		Hub:    true,
		Clock:  7,
	})

	connectorMu.Lock()
	record := connectorStates["nauvis"]
	connectorMu.Unlock()
	if record == nil {
		t.Fatal("boot state was not recorded during the startup")
	}
	if record.Clock != 7 || record.State.Planet != "nauvis" {
		t.Fatalf("recorded the wrong state: %+v", record.State)
	}
}

func TestChooseConnector(t *testing.T) {
	planet := &connectorState{Planet: "nauvis", Role: "planet", Hub: true, Clock: 1}
	space := &connectorState{Planet: "nauvis", Role: "space", Hub: true, Clock: 9}
	hublessPlanet := &connectorState{Planet: "nauvis", Role: "planet", Hub: false, Clock: 20}

	if got := chooseConnector(planet, space, true); got != planet {
		t.Fatal("startup source must be the planet hub even with a lower clock")
	}
	if got := chooseConnector(planet, space, false); got != space {
		t.Fatal("live policy must take the higher clock")
	}
	if got := chooseConnector(hublessPlanet, space, true); got != space {
		t.Fatal("a hubless planet must not overwrite the space side")
	}
	if got := chooseConnector(planet, nil, true); got != planet {
		t.Fatal("a lone planet state should be used")
	}
	if got := chooseConnector(nil, nil, true); got != nil {
		t.Fatal("two missing states should return nil")
	}
}

func TestConnectorBaySequence(t *testing.T) {
	connectorBaySeqMu.Lock()
	delete(connectorBaySeq, "nauvis|planet")
	connectorBaySeqMu.Unlock()
	t.Cleanup(func() {
		connectorBaySeqMu.Lock()
		delete(connectorBaySeq, "nauvis|planet")
		connectorBaySeqMu.Unlock()
	})

	if noteConnectorBaySeq("nauvis", "planet", 1) {
		t.Fatal("the first sequence is not a jump")
	}
	if !noteConnectorBaySeq("nauvis", "planet", 3) {
		t.Fatal("a gap in the sequence was not detected")
	}
	if noteConnectorBaySeq("nauvis", "planet", 4) {
		t.Fatal("a consecutive sequence is not a jump")
	}
	setConnectorBaySeq("nauvis", "planet", 10)
	if noteConnectorBaySeq("nauvis", "planet", 11) {
		t.Fatal("a baseline plus one is not a jump")
	}
	if !noteConnectorBaySeq("nauvis", "planet", 13) {
		t.Fatal("a gap after a baseline was not detected")
	}
}
