package api

import (
	"encoding/json"
	"log"
	"net/http"
	"runtime/debug"
)

// A panic in an HTTP handler is already survived by net/http, but silently: the connection
// is closed and nothing is said about it. A panic anywhere else is not survived at all --
// it takes the manager process with it, and with it the fleet's board, its body map and the
// watchdog. These three helpers are the difference.

// RecoverMiddleware answers a panicking handler with a 500 and a log line carrying the
// stack, rather than a dropped connection and no explanation.
func RecoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("panic serving %s %s: %v\n%s", r.Method, r.URL.Path, recovered, debug.Stack())
				w.Header().Set("Content-Type", "application/json;charset=UTF-8")
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "the manager hit an internal error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// safeGo starts a goroutine whose panic is a log line. Every background task goes through
// this: one bad push, one unreadable answer, must not take the process down.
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

// safeDo runs fn inline with the same containment. It is for a loop body that has to survive
// one bad pass rather than ending the loop that drives it.
func safeDo(what string, fn func()) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("%s panicked: %v\n%s", what, recovered, debug.Stack())
		}
	}()
	fn()
}
