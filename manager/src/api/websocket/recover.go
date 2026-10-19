package websocket

import (
	"log"
	"runtime/debug"
)

// The hub and its rooms are goroutines, and a panic anywhere but an HTTP handler takes the
// manager with it. A broken client or a closed channel becomes a log line instead.

func safeGo(what string, fn func()) {
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("%s panicked: %v\n%s", what, recovered, debug.Stack())
			}
		}()
		fn()
	}()
}

func safeDo(what string, fn func()) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("%s panicked: %v\n%s", what, recovered, debug.Stack())
		}
	}()
	fn()
}
