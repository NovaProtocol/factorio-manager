package node

import (
	"encoding/json"
	"log"
	"net/http"
	"runtime/debug"
)

// A panic in an HTTP handler is already survived by net/http, but silently. A panic in any
// other goroutine is not survived at all -- it takes the node with it, and the manager sees
// a server that stopped answering. These three helpers are the difference.

// recoverMiddleware answers a panicking handler with a 500 and a log line carrying the
// stack, rather than a dropped connection and no explanation.
func recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("panic serving %s %s: %v\n%s", r.Method, r.URL.Path, recovered, debug.Stack())
				w.Header().Set("Content-Type", "application/json;charset=UTF-8")
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "the node hit an internal error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}
