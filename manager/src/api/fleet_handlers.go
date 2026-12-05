package api

import (
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
	"github.com/gorilla/mux"
)

// The calls about the fleet rather than about one server.
//
// The board, the lifecycle buttons that act on a named server, where each player's
// body is, the shared research, and the saves as one artefact.

// ListNodesHandler is the board: what the manager knows about every server.
func ListNodesHandler(w http.ResponseWriter, r *http.Request) {
	boardMu.RLock()
	defer boardMu.RUnlock()

	out := make([]ServerState, 0, len(registry.List()))
	for _, node := range registry.List() {
		state, ok := board[node.ID]
		if !ok {
			state = ServerState{Node: node, External: node.External, Error: "not polled yet"}
		}
		out = append(out, state)
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	WriteResponse(w, out)
}

// nodeFor resolves a node named in the path, and answers 404 when it is not one of
// the servers the manager was told about.
func nodeFor(w http.ResponseWriter, r *http.Request) (nodes.Node, bool) {
	id := mux.Vars(r)["node"]

	node, known := registry.Get(id)
	if !known {
		fail(w, http.StatusNotFound, "no server %q in the topology", id)
		return nodes.Node{}, false
	}

	// The same rule the node prefix enforces: an external instance has no node behind it, so
	// there is nothing here to start, stop, restart or move between builds.
	if node.External {
		fail(w, http.StatusConflict, "%s is an external instance; this manager does not control it", id)
		return nodes.Node{}, false
	}

	return node, true
}

func NodeStartHandler(w http.ResponseWriter, r *http.Request) {
	node, ok := nodeFor(w, r)
	if !ok {
		return
	}

	var body struct {
		Save    string `json:"save"`
		Version string `json:"version"`
	}
	if r.Body != nil {
		_ = decodeBody(r, &body)
	}

	// The version the fleet is kept on, unless the caller named one. A node that is told
	// nothing starts whatever it last installed, which is how a fleet drifts.
	version := body.Version
	if version == "" {
		version = node.Version
	}
	if version == "" {
		version = currentFleetVersion()
	}

	payload := map[string]string{}
	if body.Save != "" {
		payload["save"] = body.Save
	}
	if version != "" {
		payload["version"] = version
	}

	// The set is delivered now, not on the next poll: a custom instance started the moment
	// it is created must not come up with only what the node happened to have.
	pushFleetMods()

	if err := registry.Post(node, "/start", payload, nil, nodes.LifecycleTimeout); err != nil {
		fail(w, http.StatusConflict, "could not start %s: %s", node.ID, err)
		return
	}
	setExpected(node.ID, "running")
	markStarted(node.ID)

	safego.Go("a topology push", pushTopology)
	safego.Go("a stored speed", func() { enforceStoredSpeed(node.ID) })
	safego.Go("a pause clear", unpauseFleet)
	WriteResponse(w, fmt.Sprintf("%s started", node.Name))
}

func NodeStopHandler(w http.ResponseWriter, r *http.Request) {
	node, ok := nodeFor(w, r)
	if !ok {
		return
	}

	if err := registry.Post(node, "/stop", map[string]string{}, nil, nodes.LifecycleTimeout); err != nil {
		fail(w, http.StatusConflict, "could not stop %s: %s", node.ID, err)
		return
	}
	setExpected(node.ID, "stopped")

	WriteResponse(w, fmt.Sprintf("%s stopped", node.Name))
}

func NodeRestartHandler(w http.ResponseWriter, r *http.Request) {
	node, ok := nodeFor(w, r)
	if !ok {
		return
	}

	if isRunning(node.ID) {
		if err := saveNodeLive(node); err != nil {
			fail(w, http.StatusConflict, "the server could not be saved before the restart: %s", err)
			return
		}
	}

	pushFleetMods()

	if err := registry.Post(node, "/restart", map[string]string{}, nil, nodes.LifecycleTimeout); err != nil {
		fail(w, http.StatusConflict, "could not restart %s: %s", node.ID, err)
		return
	}
	setExpected(node.ID, "running")
	markStarted(node.ID)

	// A restart is a boot like any other: the speed it is kept at has to go back on.
	safego.Go("a stored speed", func() { enforceStoredSpeed(node.ID) })

	// A server that just came back has no idea who the others are until it is told.
	safego.Go("a restart follow-up", func() {
		waitForRunning(node, 3)
		unpauseFleet()
		pushTopology()
		pushBodiesTo(node)
	})

	WriteResponse(w, fmt.Sprintf("%s restarted", node.Name))
}

// NodeVersionHandler moves one server to another Factorio build.
//
// Only that server moves: the version is a node's own decision, which is the whole
// reason a node exists rather than a baked image.
func NodeVersionHandler(w http.ResponseWriter, r *http.Request) {
	node, ok := nodeFor(w, r)
	if !ok {
		return
	}

	var body struct {
		Version string `json:"version"`
	}
	if err := decodeBody(r, &body); err != nil || strings.TrimSpace(body.Version) == "" {
		fail(w, http.StatusBadRequest, "a version is required")
		return
	}

	if isRunning(node.ID) {
		if err := saveNodeLive(node); err != nil {
			fail(w, http.StatusConflict, "the server could not be saved before the version change: %s", err)
			return
		}
	}

	var result map[string]string
	if err := registry.Post(node, "/version", map[string]string{"version": body.Version}, &result, nodes.LifecycleTimeout); err != nil {
		fail(w, http.StatusConflict, "could not move %s to %s: %s", node.ID, body.Version, err)
		return
	}

	// Remember it, so a later start of this server is on the build it was moved to rather
	// than on whatever the node last happened to install.
	node.Version = body.Version
	registry.Add(node)
	saveInstances()

	WriteResponse(w, result)
}

// waitForRunning gives a node a moment to come back before the manager tells it
// about the world. It is a courtesy, not a requirement: the poll pushes the
// topology the next time it sees the server running anyway.
func waitForRunning(node nodes.Node, attempts int) {
	for i := 0; i < attempts; i++ {
		if health, err := registry.Health(node); err == nil && health.Running {
			return
		}
		time.Sleep(time.Second)
	}
}

// SyncHandler pushes the topology and the mod set now, rather than waiting for the
// poll that would do it anyway.
func SyncHandler(w http.ResponseWriter, r *http.Request) {
	// Forgetting what each server was given is what makes this a push rather than a
	// no-op: everything is sent again, including to a server that is down and will be
	// caught by the next poll after it appears.
	topologyMu.Lock()
	topologySeen = map[string]string{}
	wasUp = map[string]bool{}
	topologyMu.Unlock()

	setMu.Lock()
	modSeen = map[string]string{}
	setMu.Unlock()

	pushTopology()
	pushFleetMods()

	pushed := 0
	for _, node := range registry.Hosted() {
		if isRunning(node.ID) {
			pushed++
		}
	}

	WriteResponse(w, map[string]int{"pushed_to": pushed, "of": len(registry.Hosted())})
}

func PlayersHandler(w http.ResponseWriter, r *http.Request) {
	bodyMu.RLock()
	defer bodyMu.RUnlock()

	out := map[string]string{}
	for name, server := range body {
		out[name] = server
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	WriteResponse(w, out)
}

// SetBodyHandler records where a player's body is and tells every server.
//
// The one fact the manager owns that no server can work out for itself: a mod runs
// inside one save and can see nothing outside it.
func SetBodyHandler(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Server string `json:"server"`
	}
	if err := decodeBody(r, &request); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}

	if request.Server != "" {
		if _, known := registry.Get(request.Server); !known {
			fail(w, http.StatusNotFound, "no server %q in the topology", request.Server)
			return
		}
	}

	name := mux.Vars(r)["name"]

	ensureBodies()
	bodyMu.Lock()
	if request.Server == "" {
		// An empty server clears the record. The mod has to see "no body", not the empty
		// string as a server id.
		delete(body, name)
	} else {
		body[name] = request.Server
	}
	bodyMu.Unlock()
	saveBodies()

	safego.Go("a body push", func() { pushBody(name) })

	WriteResponse(w, map[string]string{"player": name, "body": request.Server})
}

// ResearchHandler is the shared tech tree, with each planet's own bar alongside it.
func ResearchHandler(w http.ResponseWriter, r *http.Request) {
	research.mu.Lock()
	defer research.mu.Unlock()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	WriteResponse(w, research.view())
}

// BundleHandler asks every server to write its save now and packs all of them into
// one archive, named by instance id.
func BundleHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="factorio-fleet-saves.tar.gz"`)

	if err := bundle(w); err != nil {
		// The body is already streaming, so the only honest thing left is the log.
		log.Printf("bundle ended early: %v", err)
	}
}

func RestoreHandler(w http.ResponseWriter, r *http.Request) {
	restored, err := restore(r.Body)
	if err != nil {
		fail(w, http.StatusBadGateway, "%s", err)
		return
	}

	WriteResponse(w, map[string]any{"restored": restored})
}

func decodeBody(r *http.Request, target any) error {
	if r.Body == nil {
		return nil
	}
	return ReadJSONBody(r, target)
}

// pushBodiesTo re-asserts every known body location on one node, which is what a
// server needs after it restarts and forgets what it was told.
func pushBodiesTo(node nodes.Node) {
	if registry == nil {
		return
	}
	ensureBodies()
	bodyMu.RLock()
	defer bodyMu.RUnlock()

	for player, serverID := range body {
		if serverID == "" {
			continue
		}

		// The server id, even when it is this node's own: the mod reads its own id as
		// "this world is the body's home", while an empty string is "no body at all".
		_ = registry.Post(node, "/body", map[string]string{"player": player, "server": serverID}, nil, nodes.WriteTimeout)
	}
}
