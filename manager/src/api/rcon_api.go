package api

import (
	"encoding/json"
	"net/http"

	"github.com/gorilla/mux"
)

// InstanceCallHandler exposes the mod's call interface for one instance over HTTP, so a
// read does not need a save and a probe mod. It is the same path the manager uses itself:
// POST /api/instances/<instance>/call with {"fn":"...","args":[...]}.
//
// This is not raw Lua. The body names a function on the connector's call table; anything
// that table does not publish is rejected by the mod. Admin only.
func InstanceCallHandler(w http.ResponseWriter, r *http.Request) {
	instance := mux.Vars(r)["instance"]
	node, known := registry.Get(instance)
	if !known {
		fail(w, http.StatusNotFound, "no instance %q", instance)
		return
	}
	var body struct {
		Fn   string `json:"fn"`
		Args []any  `json:"args"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "bad call: %v", err)
		return
	}
	if body.Fn == "" {
		fail(w, http.StatusBadRequest, "a fn is required")
		return
	}
	raw, err := callMod(node, body.Fn, body.Args...)
	if err != nil {
		fail(w, http.StatusBadGateway, "%s: %v", instance, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

// InstanceCallGetHandler is the same read as a GET with ?fn= and an optional ?args= JSON
// array, so a browser or curl can read without composing a body.
func InstanceCallGetHandler(w http.ResponseWriter, r *http.Request) {
	instance := mux.Vars(r)["instance"]
	node, known := registry.Get(instance)
	if !known {
		fail(w, http.StatusNotFound, "no instance %q", instance)
		return
	}
	fn := r.URL.Query().Get("fn")
	if fn == "" {
		fail(w, http.StatusBadRequest, "a fn is required")
		return
	}
	var args []any
	if text := r.URL.Query().Get("args"); text != "" {
		if err := json.Unmarshal([]byte(text), &args); err != nil {
			fail(w, http.StatusBadRequest, "bad args: %v", err)
			return
		}
	}
	raw, err := callMod(node, fn, args...)
	if err != nil {
		fail(w, http.StatusBadGateway, "%s: %v", instance, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}
