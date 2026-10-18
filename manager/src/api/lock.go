package api

import "net/http"

// While a conversion runs, the manager is closed.
//
// A conversion is a world change every server is built from, so anything else that would act
// on the fleet is refused rather than allowed to race it -- starting a server while the
// manager is converting, or replacing a save underneath it, is how a fleet ends up loading a
// full save on every server at once.
//
// Reads stay open, so the pages can still be looked at, and the conversion's own status and
// stop routes stay open: the page has to be able to say what the conversion is doing, and the
// stop button has to work at any point, without exception.
func ConversionLockMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !conversion.isRunning() ||
			r.Method == http.MethodGet ||
			r.Method == http.MethodHead ||
			r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}

		switch r.URL.Path {
		case "/api/fleet/saves/convert/status", "/api/fleet/saves/convert/cancel":
			next.ServeHTTP(w, r)
			return
		}

		fail(w, http.StatusLocked, "a conversion is running; the manager is locked until it finishes")
	})
}
