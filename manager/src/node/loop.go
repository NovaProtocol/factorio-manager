package node

import (
	"fmt"
	"log"
	"runtime/debug"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// One loop owns the game.
//
// Everything that reaches into the game -- an RCON command, a mod call, starting
// or stopping the process -- is submitted as a job and runs here, one at a time.
// That is not a convenience: RCON is a single request/response channel, and
// Factorio's own console cannot be driven by two callers at once, so the queue is
// what stops two HTTP requests from interleaving on one connection.
//
// The second half of the rule is the owner's: the loop only does its own work
// when there is nothing to do. Housekeeping -- reading research state, telemetry
// and the mod's event queue -- happens between jobs, never in front of one, so a
// manager that polls hard cannot starve an actual command, and a command that
// takes thirty seconds (a save-and-quit) simply pauses the polling.

type job struct {
	name  string
	run   func() (any, error)
	reply chan jobResult
}

type jobResult struct {
	value any
	err   error
}

// submit runs one job on the loop and waits for its answer.
//
// The timeout is the caller's, not the loop's: a start or a stop legitimately
// takes tens of seconds, while a state read should not be waited on at all --
// reads come from the cache and never enter the queue.
func (n *Node) submit(name string, timeout time.Duration, run func() (any, error)) (any, error) {
	queued := job{name: name, run: run, reply: make(chan jobResult, 1)}

	// A queue that is genuinely full means the loop is far behind. Waiting here
	// would pile up requests behind a stalled game, so this fails fast instead and
	// lets the caller report a busy node rather than hanging a browser.
	select {
	case n.jobs <- queued:
	case <-time.After(queueWait):
		return nil, fmt.Errorf("queue is full, %s was not accepted", name)
	}

	select {
	case result := <-queued.reply:
		return result.value, result.err
	case <-time.After(timeout):
		return nil, fmt.Errorf("%s did not finish within %s", name, timeout)
	}
}

const (
	queueDepth = 64
	queueWait  = 10 * time.Second
)

// loop is the single reader of the queue.
func (n *Node) loop() {
	timer := time.NewTimer(n.interval)
	defer timer.Stop()

	for {
		select {
		case queued := <-n.jobs:
			n.runJob(queued)

		// A caller that has just written something can ask for a refresh now rather
		// than waiting out the interval, which is what keeps a read taken straight
		// after a write from answering with the value that was being replaced.
		case <-n.wake:
			if n.idle(len(n.jobs)) {
				safego.Do("housekeeping", n.housekeep)
			}
			timer.Reset(n.interval)

		case <-timer.C:
			// The queue wins. Select picks at random when two cases are ready, so
			// this check is what makes "housekeeping only when idle" true rather
			// than likely: with work waiting, the loop goes straight back to it and
			// the timer fires again on the next pass.
			if n.idle(len(n.jobs)) {
				safego.Do("housekeeping", n.housekeep)
			} else {
				log.Printf("[%s] %d job(s) waiting, skipping housekeeping", n.instance, len(n.jobs))
			}
			timer.Reset(n.interval)
		}
	}
}

// idle is the rule the loop runs by, as a predicate so it can be tested without a
// game: nothing is queued, and the last pass is older than the interval.
func (n *Node) idle(queued int) bool {
	if queued > 0 {
		return false
	}
	return time.Since(n.lastHousekeep) >= n.interval
}

// runContained runs one job with its panic turned into an error.
//
// Every call into the game -- a start, a stop, a mod install, an RCON command -- goes
// through the loop. A panic in one of them would otherwise end the goroutine that owns the
// game, and the node would sit there with a process it can no longer drive.
func runContained(run func() (any, error)) (value any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic: %v", recovered)
			log.Printf("job panicked: %v\n%s", recovered, debug.Stack())
		}
	}()

	return run()
}

func (n *Node) runJob(queued job) {
	started := time.Now()
	value, err := runContained(queued.run)

	if err != nil {
		log.Printf("[%s] job %s failed after %s: %v", n.instance, queued.name, time.Since(started).Round(time.Millisecond), err)
	} else if elapsed := time.Since(started); elapsed > time.Second {
		log.Printf("[%s] job %s took %s", n.instance, queued.name, elapsed.Round(time.Millisecond))
	}

	// Buffered, so a caller that has already given up cannot wedge the loop.
	queued.reply <- jobResult{value: value, err: err}
}
