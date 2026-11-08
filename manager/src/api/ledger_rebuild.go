package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// Ledger rebuild.
//
// The active profile's ledger is rebuilt by starting one copied save at a time, reading
// the connector state through the same UDP API the live mirror uses, and killing the
// process without saving. Space is read for every planet; each planet is read for its own
// side. This is intentionally not a second debug mod: the connector's own state call is
// the only source of truth, and the temporary saves are copies.

var ledgerRebuild = struct {
	sync.Mutex
	running bool
	stage   string
	error   string
	at      time.Time
}{}

type ledgerRebuildReply struct {
	Status  string   `json:"status"`
	Summary string   `json:"summary"`
	Details []string `json:"details,omitempty"`
}

func startLedgerRebuild(w http.ResponseWriter, r *http.Request) {
	if id := firstRunningHosted(); id != "" {
		fail(w, http.StatusConflict, "%s is running; stop the profile before rebuilding the ledger", id)
		return
	}

	ledgerRebuild.Lock()
	if ledgerRebuild.running {
		ledgerRebuild.Unlock()
		fail(w, http.StatusConflict, "a ledger rebuild is already running")
		return
	}
	ledgerRebuild.running = true
	ledgerRebuild.stage = "starting"
	ledgerRebuild.error = ""
	ledgerRebuild.at = time.Now().UTC()
	ledgerRebuild.Unlock()

	safeGo("ledger rebuild", runLedgerRebuild)
	WriteResponse(w, ledgerRebuildReply{
		Status:  "warn",
		Summary: "Ledger rebuild started; the profile is stopped and no temporary save will be kept.",
	})
}

func ledgerRebuildState() ledgerRebuildReply {
	ledgerRebuild.Lock()
	defer ledgerRebuild.Unlock()
	status := "ok"
	if ledgerRebuild.running {
		status = "warn"
	}
	if ledgerRebuild.error != "" {
		status = "error"
	}
	summary := ledgerRebuild.stage
	if ledgerRebuild.error != "" {
		summary = ledgerRebuild.error
	}
	return ledgerRebuildReply{Status: status, Summary: summary}
}

func runLedgerRebuild() {
	defer func() {
		ledgerRebuild.Lock()
		ledgerRebuild.running = false
		ledgerRebuild.Unlock()
	}()

	active := activeProfile()
	if active.Dir == "" {
		setRebuildError("no active profile")
		return
	}

	// Keep the old database as a recovery point. A failed rebuild restores it.
	old := ledgerPath()
	backup := old + ".pre-rebuild"
	ledgerClose()
	if _, err := os.Stat(old); err == nil {
		_ = os.Remove(backup)
		if err := os.Rename(old, backup); err != nil {
			setRebuildError("could not preserve the old ledger: " + err.Error())
			return
		}
	}
	_ = os.Remove(old + "-wal")
	_ = os.Remove(old + "-shm")
	if _, err := ledgerOpen(); err != nil {
		setRebuildError("could not create a fresh ledger: " + err.Error())
		restoreLedgerBackup(backup)
		return
	}

	space, hasSpace := spaceInstance()
	if hasSpace {
		state, err := rebuildOne(space, nil)
		if err != nil {
			setRebuildError("space: " + err.Error())
			restoreLedgerBackup(backup)
			return
		}
		for _, planet := range ledgerExpectedPlanets() {
			if err := ledgerApplyState(state[planet]); err != nil {
				setRebuildError("space " + planet + ": " + err.Error())
				restoreLedgerBackup(backup)
				return
			}
		}
	}

	for _, node := range registry.Hosted() {
		if node.Kind != "planet" {
			continue
		}
		state, err := rebuildOne(node, []string{node.ID})
		if err != nil {
			setRebuildError(node.ID + ": " + err.Error())
			restoreLedgerBackup(backup)
			return
		}
		if err := ledgerApplyState(state[node.ID]); err != nil {
			setRebuildError(node.ID + ": " + err.Error())
			restoreLedgerBackup(backup)
			return
		}
	}

	ledgerRebuild.Lock()
	ledgerRebuild.stage = "complete"
	ledgerRebuild.Unlock()
	_ = os.Remove(backup)
	log.Printf("ledger: rebuilt %s from temporary connector reads", active.Name)
}

func setRebuildError(message string) {
	ledgerRebuild.Lock()
	ledgerRebuild.stage = "failed"
	ledgerRebuild.error = message
	ledgerRebuild.Unlock()
	log.Printf("ledger rebuild: %s", message)
}

func restoreLedgerBackup(backup string) {
	ledgerClose()
	_ = os.Remove(ledgerPath())
	_ = os.Remove(ledgerPath() + "-wal")
	_ = os.Remove(ledgerPath() + "-shm")
	if _, err := os.Stat(backup); err == nil {
		if err := os.Rename(backup, ledgerPath()); err != nil {
			log.Printf("ledger rebuild: could not restore %s: %v", backup, err)
		}
	}
}

// rebuildOne starts a copy of one node's save, reads the requested connector states and
// kills the process. It returns a map keyed by planet so the space side can be read once.
func rebuildOne(node nodes.Node, planets []string) (map[string]connectorState, error) {
	if node.External {
		return nil, fmt.Errorf("external instances cannot be rebuilt")
	}
	copyName := node.ID + ".ledger-rebuild.zip"
	source := filepath.Join(profileSavesDir(), node.ID+".zip")
	target := filepath.Join(profileSavesDir(), copyName)
	if err := copyLedgerSave(source, target); err != nil {
		return nil, fmt.Errorf("copy save: %w", err)
	}
	defer os.Remove(target)

	if err := registry.Post(node, "/start", map[string]string{"save": copyName}, nil, nodes.LifecycleTimeout); err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}
	defer func() {
		_ = registry.Post(node, "/kill", map[string]string{}, nil, nodes.WriteTimeout)
		waitForNotRunning(node, 30*time.Second)
	}()

	// A save can open tick-paused; the pause endpoint uses its bootstrap RCON fallback
	// exactly as a normal start does. No save is written after this.
	_ = registry.Post(node, "/pause", map[string]bool{"paused": false}, nil, nodes.WriteTimeout)

	// The node API returns once the process is started, not once the mod is listening.
	// Poll the connector state until the UDP RPC answers.
	var last error
	for attempt := 0; attempt < 30; attempt++ {
		time.Sleep(time.Second)
		states := map[string]connectorState{}
		ok := true
		targets := planets
		if targets == nil {
			targets = ledgerExpectedPlanets()
		}
		for _, planet := range targets {
			raw, err := callModTimeout(node, 8*time.Second, "connector_state", planet)
			if err != nil {
				last = err
				ok = false
				break
			}
			var state connectorState
			if err := json.Unmarshal(raw, &state); err != nil {
				last = err
				ok = false
				break
			}
			if state.Planet == "" {
				state.Planet = planet
			}
			states[planet] = state
		}
		if ok {
			return states, nil
		}
	}
	return nil, fmt.Errorf("connector state did not answer: %v", last)
}

func waitForNotRunning(node nodes.Node, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if health, err := registry.Health(node); err != nil || !health.Running {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func copyLedgerSave(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := out.ReadFrom(in); err != nil {
		return err
	}
	return out.Sync()
}

// ledgerRebuildStatusHandler is the small poll the Debug page uses while a rebuild is in
// flight.
func ledgerRebuildStatusHandler(w http.ResponseWriter, r *http.Request) {
	WriteResponse(w, ledgerRebuildState())
}
