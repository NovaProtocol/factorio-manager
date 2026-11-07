package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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

func TestPlanetPadStateMirrorsIncomingDespiteOlderClock(t *testing.T) {
	resetConnectorStartup(t)

	type call struct {
		Function string
		Planet   string
		Groups   map[string]any
	}
	calls := make(chan call, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/call" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Fn   string `json:"fn"`
			Args []any  `json:"args"`
		}
		_ = json.Unmarshal(raw, &body)
		groups, _ := body.Args[1].(map[string]any)
		calls <- call{Function: body.Fn, Planet: body.Args[0].(string), Groups: groups}
		_ = json.NewEncoder(w).Encode(map[string]string{"output": `{"ok":true,"verified":true}`})
	}))
	defer server.Close()

	previousRegistry := registry
	previousStates := connectorStates
	previousIncoming := connectorIncoming
	previousOutgoing := connectorOutgoing
	previousBufferP := connectorBufferP
	previousBufferS := connectorBufferS
	t.Cleanup(func() {
		registry = previousRegistry
		connectorStates = previousStates
		connectorIncoming = previousIncoming
		connectorOutgoing = previousOutgoing
		connectorBufferP = previousBufferP
		connectorBufferS = previousBufferS
	})

	registry = nodes.NewRegistry([]nodes.Node{
		{ID: "space", Name: "Space", API: server.URL, Kind: "space"},
	})
	connectorStates = map[string]*connectorRecord{}
	connectorIncoming = map[string]platformRequestList{}
	connectorOutgoing = map[string]platformRequestList{}
	connectorBufferP = map[string]bufferRecord{}
	connectorBufferS = map[string]bufferRecord{}

	// The space side has advanced its own clock; the planet pad edit is older. The old
	// whole-state clock check dropped this push, so the space incoming group never changed.
	connectorStates["gleba"] = &connectorRecord{Planet: "gleba", Role: "space", Clock: 5000}
	handleConnectorState(connectorState{
		Planet:   "gleba",
		Role:     "planet",
		Exists:   true,
		Hub:      true,
		Clock:    17,
		Incoming: platformRequestList{{Item: "landfill", Quality: "normal", Count: 10}},
	})

	select {
	case got := <-calls:
		if got.Function != "sync_apply_groups" || got.Planet != "gleba" {
			t.Fatalf("wrong mirror call: %+v", got)
		}
		incoming, ok := got.Groups["incoming"].([]any)
		if !ok || len(incoming) != 1 {
			t.Fatalf("planet incoming was not mirrored to space: %#v", got.Groups)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the planet pad state was not mirrored")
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

func TestWithNewestLayoutUsesBaySeqNotClock(t *testing.T) {
	planet := &connectorState{Clock: 900, BaySeq: 3, Bays: intPtr(3), Layout: "a;b;c"}
	space := &connectorState{Clock: 100, BaySeq: 4, Bays: intPtr(4), Layout: "a;b;c;d"}
	canonical := chooseConnector(planet, space, false)
	if canonical != planet {
		t.Fatal("the clock policy should have picked the planet side")
	}
	got := withNewestLayout(canonical, planet, space)
	if got.Bays == nil || *got.Bays != 4 || got.Layout != "a;b;c;d" {
		t.Fatalf("the newest bay layout did not win: %#v", got)
	}
	if got.Clock != planet.Clock {
		t.Fatal("the request clock was changed by the layout decision")
	}
}

func intPtr(value int) *int { return &value }

func TestWithNewestLayoutPrefersHigherBayCount(t *testing.T) {
	planet := &connectorState{Clock: 900, BaySeq: 903, Bays: intPtr(418), Layout: "a;b"}
	space := &connectorState{Clock: 100, BaySeq: 0, Bays: intPtr(437), Layout: "a;b;c"}
	canonical := chooseConnector(planet, space, false)
	got := withNewestLayout(canonical, planet, space)
	if got.Bays == nil || *got.Bays != 437 || got.Layout != "a;b;c" {
		t.Fatalf("the higher entity count did not win: %#v", got)
	}
}
