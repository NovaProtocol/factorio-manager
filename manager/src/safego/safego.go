// Package safego contains a goroutine that survives a panic.
//
// The API package, the websocket package and the node package each had their own
// copy of these two functions. One copy means one place to change the log line,
// and a panic in any of them is reported the same way.
package safego

import (
	"log"
	"runtime/debug"
)

// Go runs fn in its own goroutine. A panic inside it is logged and contained:
// one bad request must not take the process down.
func Go(what string, fn func()) {
	go Do(what, fn)
}

// Do runs fn inline with the same containment. It is for a loop body that has to
// survive one bad pass rather than ending the loop that drives it.
func Do(what string, fn func()) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("%s panicked: %v\n%s", what, recovered, debug.Stack())
		}
	}()
	fn()
}
