package api

import (
	"log"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// The watchdog: what the fleet does when one of its servers is not there.
//
// The manager is the only thing that can see all six at once, so it is the only thing that
// can decide this. Every poll it already learns two things about each server -- whether it
// answers at all, and whether the game on it is still running -- and those two are the
// whole question:
//
//   - A server that has stopped answering is *quiet*. The fleet is held still: everything
//     that is running is paused, because a world that runs on while one of its parts is
//     missing is a world that has moved on without it.
//   - A server whose game is no longer running is *dead*. The rest are killed, and killed
//     without saving. Saving five planets while the sixth is missing is data loss that no
//     rollback undoes; losing the ticks since the last save is a long rollback, which is
//     the lesser thing, and it is the one somebody can undo.
//
// Nothing is done on the strength of a single poll. A server being restarted for a mod
// update is briefly not running, and a watchdog that acted on that would kill a healthy
// fleet every time it was updated.

const (
	// How many polls in a row a condition has to hold before anything is done about it.
	watchdogPolls = 3

	// How long after a deliberate fleet operation the watchdog keeps its hands off: the
	// manager's own start, stop, kill, pause and conversion all look exactly like the
	// faults the watchdog exists to catch.
	watchdogQuiet = 90 * time.Second
)

var (
	watchMu     sync.Mutex
	watchHold   string // "", "paused" or "killed"
	quietStreak int
	deadStreak  int
	hungStreak  int
	busyUntil   time.Time
)

// fleetOperation marks a deliberate change, from the manager's own hand, so the watchdog
// does not mistake it for a fault.
func fleetOperation() {
	watchMu.Lock()
	busyUntil = time.Now().Add(watchdogQuiet)
	watchMu.Unlock()
}

// releaseFleet says the fleet is whole again and undoes a hold, if one is in place.
func releaseFleet() {
	watchMu.Lock()
	held := watchHold
	watchHold = ""
	quietStreak, deadStreak = 0, 0
	watchMu.Unlock()

	if held != "paused" {
		return
	}

	// Only the pause is undone here. A killed fleet is a stopped fleet, and starting it
	// again is a decision with a save behind it -- somebody's to make, not this loop's.
	out := fleetAction("/pause", map[string]bool{"paused": false}, nodes.WriteTimeout, true)
	log.Printf("watchdog: the fleet is whole again, resuming: %v", out)
}

// hungStop says a stop was asked for and the game is still there.
//
// It is the one direction a server expected to be stopped is still watched in: a stop that
// has left a game running blocks the save schedule ("the world cannot be saved while X
// stopped") until something finishes it. A stop that worked, and a world nobody has formed an
// opinion about, are both fine.
func hungStop(id string, state ServerState) bool {
	return expectedFor(id) == "stopped" && state.Running && state.Reachable
}

// watchdog looks at one poll's worth of state and decides.
func watchdog(states map[string]ServerState) {
	running := []nodes.Node{}
	quiet := []string{}
	dead := []string{}
	hungStops := []string{}

	for _, node := range registry.List() {
		state, known := states[node.ID]
		if !known {
			continue
		}

		// An external instance is not ours to judge: it never answers, by design.
		if node.External {
			continue
		}

		// A server the manager meant to be running can go quiet or die, and both are faults.
		// One it meant to stop is also watched, but only in one direction: a stop that has
		// left a game running is a stop that has hung, and a hung stop blocks the save
		// schedule forever ("the world cannot be saved while X stopped"). Measured: a wedged
		// stop sat for eighteen minutes with five games still up.
		//
		// A server that stopped *and has actually stopped* is not a fault, and neither is one
		// nobody has formed an opinion about -- treating either as one is what once killed a
		// deliberately stopped fleet.
		switch expectedFor(node.ID) {
		case "running":
		case "stopped":
			if hungStop(node.ID, state) {
				hungStops = append(hungStops, node.ID)
			}
			continue
		default:
			continue
		}

		switch {
		case !state.Reachable:
			quiet = append(quiet, node.ID)
		case !state.Running:
			dead = append(dead, node.ID)
		default:
			running = append(running, node)
		}
	}

	watchMu.Lock()
	if time.Now().Before(busyUntil) {
		watchMu.Unlock()
		return
	}

	if len(quiet) > 0 {
		quietStreak++
	} else {
		quietStreak = 0
	}
	if len(dead) > 0 {
		deadStreak++
	} else {
		deadStreak = 0
	}

	// A fleet with nothing running has nothing to protect: a stopped world is not a fault,
	// and the holds from an earlier fault do not apply to it. A hung stop is the exception --
	// games left up by a stop that never finished are exactly what there is to finish.
	if len(running) == 0 && len(hungStops) == 0 {
		watchHold = ""
		watchMu.Unlock()
		return
	}

	// A stop that has left games running is retried as a stop. It is not a crash and not a
	// deliberate stop, so neither of the holds below applies; it is the manager finishing the
	// operation it was already asked to do.
	if len(hungStops) > 0 {
		hungStreak++
		watchMu.Unlock()
		if hungStreak >= watchdogPolls {
			hungStreak = 0
			log.Printf("watchdog: stop did not finish, %v still running; stopping them again", hungStops)
			out := fleetAction("/stop", map[string]string{}, nodes.LifecycleTimeout, true)
			log.Printf("watchdog: stop retried: %v", out)
		}
		return
	}
	hungStreak = 0

	hold := watchHold
	quietStreakNow, deadStreakNow := quietStreak, deadStreak
	watchMu.Unlock()

	// Wholeness first: if nothing is wrong and something is held, let it go.
	if len(quiet) == 0 && len(dead) == 0 {
		if hold != "" {
			releaseFleet()
		}
		return
	}

	// Dead is worse than quiet, and it wins: a missing game is not coming back on its own,
	// while a server that is merely quiet may just be busy.
	if len(dead) > 0 && deadStreakNow >= watchdogPolls && hold != "killed" {
		watchMu.Lock()
		watchHold = "killed"
		watchMu.Unlock()

		log.Printf("watchdog: %v not running, killing the fleet without saving", dead)
		out := fleetAction("/kill", map[string]string{}, nodes.WriteTimeout, true)
		log.Printf("watchdog: killed: %v", out)
		return
	}

	if len(quiet) > 0 && quietStreakNow >= watchdogPolls && hold == "" {
		watchMu.Lock()
		watchHold = "paused"
		watchMu.Unlock()

		log.Printf("watchdog: %v not answering, holding the fleet still", quiet)
		out := fleetAction("/pause", map[string]bool{"paused": true}, nodes.WriteTimeout, true)
		log.Printf("watchdog: held: %v", out)
	}
}

// holdWatchdogFor keeps the watchdog's hands off for the length of a deliberate operation
// that outlives fleetOperation's fixed window. A conversion runs for tens of minutes; once
// that window lapses the servers it stopped look dead, and the watchdog kills the fleet
// halfway through -- which is exactly what it did to a conversion here.
func holdWatchdogFor(d time.Duration) {
	busyUntil = time.Now().Add(d)
}

// setExpected records what the manager has decided a server should be doing. The value is
// also persisted per profile: a manager restart must not turn a crashed server into an
// intentional stop.
func setExpected(id, value string) {
	expectedMu.Lock()
	changed := expected[id] != value
	expected[id] = value
	expectedMu.Unlock()
	if changed {
		persistExpected()
	}
}

// expectedFor is that decision, or "" when the manager has not made one.
func expectedFor(id string) string {
	expectedMu.RLock()
	defer expectedMu.RUnlock()
	return expected[id]
}

// markExpected maps a lifecycle call to the state it asks for. A pause is not a lifecycle
// change, and leaves the expectation alone.
func markExpected(id, path string) {
	switch path {
	case "/start", "/restart":
		setExpected(id, "running")
	case "/stop", "/kill":
		setExpected(id, "stopped")
	}
}
