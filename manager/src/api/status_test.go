package api

import (
	"testing"
	"time"
)

func resetStatus(t *testing.T) {
	t.Helper()
	statusMu.Lock()
	heartbeats = map[string]*serverHeartbeat{}
	statusInFlight = map[string]bool{}
	statusSig = map[string]string{}
	statusAt = map[string]time.Time{}
	statusMu.Unlock()
	t.Cleanup(func() {
		statusMu.Lock()
		heartbeats = map[string]*serverHeartbeat{}
		statusInFlight = map[string]bool{}
		statusSig = map[string]string{}
		statusAt = map[string]time.Time{}
		statusMu.Unlock()
	})
}

func TestHeartbeatUpsOnlineRestart(t *testing.T) {
	resetStatus(t)

	if online := statusIsOnline("nauvis"); online != nil {
		t.Fatal("a server never heard from must be unknown, not online or offline")
	}

	handleServerHeartbeat([]byte(`{"instance":"nauvis","tick":100,"speed":1,"players":2,"player_names":["b","a"],"version":"2.1.24"}`))
	first := statusPayloadFor("nauvis")
	if first.Online == nil || !*first.Online {
		t.Fatal("a fresh heartbeat is not online")
	}
	if first.Players == nil || *first.Players != 2 {
		t.Fatal("players not stored")
	}
	if first.UPS != nil {
		t.Fatal("the first heartbeat cannot produce a UPS delta")
	}
	if first.Version != "2.1.24" {
		t.Fatal("version not stored")
	}
	if first.UptimeSeconds != nil {
		t.Fatal("uptime should be unknown until the manager starts the server")
	}

	time.Sleep(20 * time.Millisecond)
	handleServerHeartbeat([]byte(`{"instance":"nauvis","tick":160,"speed":1,"players":2,"player_names":["b","a"],"version":"2.1.24"}`))
	second := statusPayloadFor("nauvis")
	if second.UPS == nil || *second.UPS <= 0 {
		t.Fatal("UPS was not derived from the tick delta")
	}

	handleServerHeartbeat([]byte(`{"instance":"nauvis","tick":5,"speed":1,"players":0,"player_names":[],"version":"2.1.24"}`))
	restarted := statusPayloadFor("nauvis")
	if restarted.UPS != nil {
		t.Fatal("UPS must reset on a restart")
	}
	if restarted.UptimeSeconds == nil {
		t.Fatal("uptime must restart on a restart")
	}

	statusMu.Lock()
	heartbeats["nauvis"].lastSeen = time.Now().Add(-6 * time.Second)
	statusMu.Unlock()
	if online := statusIsOnline("nauvis"); online == nil || *online {
		t.Fatal("a server silent for more than five seconds is offline")
	}
	offline := statusPayloadFor("nauvis")
	if offline.Online == nil || *offline.Online {
		t.Fatal("the payload did not carry the offline state")
	}
}

func TestMarkStartedSetsUptime(t *testing.T) {
	resetStatus(t)
	handleServerHeartbeat([]byte(`{"instance":"nauvis","tick":100,"speed":1,"players":1,"player_names":["a"],"version":"2.1.24"}`))
	time.Sleep(10 * time.Millisecond)
	markStarted("nauvis")
	payload := statusPayloadFor("nauvis")
	if payload.UptimeSeconds == nil || *payload.UptimeSeconds < 0 {
		t.Fatal("markStarted did not set a start time")
	}
	statusMu.Lock()
	ups := heartbeats["nauvis"].ups
	statusMu.Unlock()
	if ups != nil {
		t.Fatal("markStarted must clear the old UPS")
	}
}

func TestStatusSignatureIgnoresUPSAndUptime(t *testing.T) {
	resetStatus(t)
	handleServerHeartbeat([]byte(`{"instance":"nauvis","tick":100,"speed":1,"players":1,"player_names":["a"],"version":"2.1.24"}`))
	payload := statusPayloadFor("nauvis")
	base := statusSignature(payload)

	ups := 12.3
	uptime := 99.0
	payload.UPS = &ups
	payload.UptimeSeconds = &uptime
	if statusSignature(payload) != base {
		t.Fatal("UPS and uptime must not be in the changed signature")
	}

	payload.Version = "2.2.0"
	if statusSignature(payload) == base {
		t.Fatal("a version change must be in the signature")
	}
}
