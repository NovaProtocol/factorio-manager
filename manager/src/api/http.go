package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"

	"github.com/OpenFactorioServerManager/factorio-server-manager/bootstrap"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/gorilla/mux"
	"github.com/gorilla/sessions"
)

// The plumbing every handler shares, plus the one thing that is new: knowing which
// node a request is about.
//
// The manager's interface is the same interface it always was; what changed is that
// each page is about *one* of six servers rather than about a game running in this
// container. That server comes from the path, and this is where the path turns into
// a node.

const readHttpBodyError = "Could not read the Request Body."

// One key of its own: auth.go already has a contextKey, and two constants of the
// same type in one package would collide.
type nodeContext string

const nodeContextKey nodeContext = "node"

// NodeMiddleware resolves the node a node-scoped request is about.
//
// It runs after the auth middleware, so an unknown node answers 404 rather than
// leaking which ids exist to a caller who is not logged in.
func NodeMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := mux.Vars(r)["node"]

		node, known := registry.Get(id)
		if !known {
			WriteResponse(w, fmt.Sprintf("no server %q in the topology", id))
			w.WriteHeader(http.StatusNotFound)
			return
		}

		// An external instance has no node behind it. Every node-scoped call -- start, stop,
		// logs, saves, mods, console -- is a call this manager cannot make.
		if node.External {
			WriteResponse(w, fmt.Sprintf("%s is an external instance; this manager does not control it", id))
			w.WriteHeader(http.StatusConflict)
			return
		}

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), nodeContextKey, node)))
	})
}

// ServerOffMiddleware refuses a call that has to happen with the game stopped.
//
// It asks the node rather than reading a local flag, because the process being
// asked about is that node's. A node that cannot answer is treated as "running":
// refusing a change while the manager cannot see the game is the safe direction.
func ServerOffMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		node, ok := nodeFrom(r)
		if ok {
			if health, err := registry.Health(node); err == nil && health.Running {
				WriteResponse(w, "this server is still running")
				w.WriteHeader(http.StatusLocked)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func nodeFrom(r *http.Request) (nodes.Node, bool) {
	node, ok := r.Context().Value(nodeContextKey).(nodes.Node)
	return node, ok
}

// mustNode is for handlers that cannot run at all without a node. The middleware
// has already answered 404 for an unknown id, so a miss here is a wiring mistake,
// not a request that can be recovered from.
func mustNode(w http.ResponseWriter, r *http.Request) (nodes.Node, bool) {
	node, ok := nodeFrom(r)
	if !ok {
		log.Printf("handler %s was routed without a node", r.URL.Path)
		WriteResponse(w, "this call needs a server")
		w.WriteHeader(http.StatusInternalServerError)
		return nodes.Node{}, false
	}
	return node, true
}

func WriteResponse(w http.ResponseWriter, data interface{}) {
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("Error writing response: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
	}
}

func ReadRequestBody(w http.ResponseWriter, r *http.Request) (body []byte, resp interface{}, err error) {
	if r.Body == nil {
		resp = fmt.Sprintf("%s: no request body", readHttpBodyError)
		log.Println(resp)
		w.WriteHeader(http.StatusBadRequest)
		err = errors.New("no request body")
		return
	}

	body, err = io.ReadAll(r.Body)
	if err != nil {
		resp = fmt.Sprintf("%s: %s", readHttpBodyError, err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
	}
	return
}

func ReadSessionStore(w http.ResponseWriter, r *http.Request, name string) (session *sessions.Session, resp interface{}, err error) {
	session, err = sessionStore.Get(r, name)
	if err != nil {
		resp = fmt.Sprintf("Error reading session cookie [%s]: %s", name, err)
		log.Println(resp)
		if session != nil {
			session.Options.MaxAge = -1
			if err2 := session.Save(r, w); err2 != nil {
				log.Printf("Error deleting session cookie: %s", err2)
			}
		}
		w.WriteHeader(http.StatusUnauthorized)
	}
	return
}

func SaveSession(w http.ResponseWriter, r *http.Request, session *sessions.Session) (resp interface{}, err error) {
	err = session.Save(r, w)
	if err != nil {
		resp = fmt.Sprintf("Error saving session cookie: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
	}
	return
}

// ReadJSONBody decodes a JSON body, tolerating an empty one: most of these
// endpoints take an optional body.
func ReadJSONBody(r *http.Request, target any) error {
	if r.Body == nil {
		return nil
	}

	if err := json.NewDecoder(r.Body).Decode(target); err != nil && err != io.EOF {
		return err
	}

	return nil
}

// fail is the shape every refusal takes: write what went wrong, with a status.
func fail(w http.ResponseWriter, status int, format string, args ...any) {
	resp := fmt.Sprintf(format, args...)
	log.Println(resp)

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	w.WriteHeader(status)
	WriteResponse(w, resp)
}

// statePath is where the manager keeps one of its own files -- the fleet mod set,
// the pack list -- never a server's.
func statePath(name string) string {
	return filepath.Join(bootstrap.GetConfig().StateDir, name)
}
