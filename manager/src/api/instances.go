package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/gorilla/mux"
)

// The fleet as data.
//
// SERVERS_JSON seeds the six core instances on a fresh state directory; after that this file
// is the source, so an instance added, renamed or made external at runtime survives a restart.
// Nothing here edits compose.
const instancesFile = "servers.json"

// InstancesFromSeed returns the fleet to run, seeding the file on first start.
func InstancesFromSeed(seed []nodes.Node) []nodes.Node {
	raw, err := os.ReadFile(statePath(instancesFile))
	if err == nil {
		var list []nodes.Node
		if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
			log.Printf("instances: %d loaded from %s", len(list), instancesFile)
			return list
		}
		log.Printf("instances: %s is unreadable, seeding from SERVERS_JSON", instancesFile)
	}

	if err := writeInstances(seed); err != nil {
		log.Printf("instances: could not seed %s: %v", instancesFile, err)
	}
	return seed
}

func writeInstances(list []nodes.Node) error {
	encoded, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(statePath(instancesFile), encoded, 0o644)
}

// saveInstances persists the current fleet. Called after every mutation.
func saveInstances() {
	if registry == nil {
		return
	}
	if err := writeInstances(registry.List()); err != nil {
		log.Printf("instances: could not write %s: %v", instancesFile, err)
	}
}

// instanceView is one row of the interface: the model plus what the board knows, and the
// `internal` spelling the page uses (the model stores the inverse so a seed without the field
// means internal).
type instanceView struct {
	nodes.Node
	Internal bool   `json:"internal"`
	Expected string `json:"expected,omitempty"`
}

func instanceViews() []instanceView {
	list := registry.List()
	out := make([]instanceView, 0, len(list))
	for _, node := range list {
		// A planet owns its planet even when the seed did not say so.
		if len(node.Surfaces) == 0 && node.Kind == "planet" {
			node.Surfaces = []nodes.Surface{{ID: node.ID, Kind: "planet", Primary: true}}
		}
		out = append(out, instanceView{
			Node:     node,
			Internal: !node.External,
			Expected: expectedFor(node.ID),
		})
	}
	return out
}

// ListInstancesHandler is the fleet as the interface sees it.
func ListInstancesHandler(w http.ResponseWriter, r *http.Request) {
	WriteResponse(w, instanceViews())
}

// pushTopologySoon forgets what was last sent and pushes at once, rather than waiting for a
// signature to expire. Every change to the fleet is a change the map needs.
func pushTopologySoon() {
	topologyMu.Lock()
	topologySeen = map[string]string{}
	topologyMu.Unlock()
	safeGo("a topology push", pushTopology)
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func instanceID(name string) string {
	id := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if id == "" {
		id = "custom"
	}
	return id
}

// uniqueInstanceID adds a numeric suffix rather than rejecting a name that already exists.
func uniqueInstanceID(name string) string {
	base := instanceID(name)
	id := base
	for i := 2; ; i++ {
		if _, taken := registry.Get(id); !taken {
			return id
		}
		id = fmt.Sprintf("%s-%d", base, i)
	}
}

type instanceRequest struct {
	Name     string          `json:"name"`
	Internal *bool           `json:"internal"`
	Address  string          `json:"address"`
	Research string          `json:"research"`
	Editor   bool            `json:"editor"`
	Surfaces []nodes.Surface `json:"surfaces"`
}

func (body instanceRequest) research(defaultMode string) string {
	switch body.Research {
	case "sync", "copy", "all", "none":
		return body.Research
	default:
		return defaultMode
	}
}

// CreateInstanceHandler adds a custom server. An internal one is hosted by the node master
// (provisioned before it appears); an external one is assumed to exist at its address.
func CreateInstanceHandler(w http.ResponseWriter, r *http.Request) {
	var body instanceRequest
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}

	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" {
		fail(w, http.StatusBadRequest, "a custom server needs a name; it is the map button")
		return
	}

	internal := body.Internal == nil || *body.Internal
	if internal {
		fail(w, http.StatusNotImplemented,
			"hosting a new instance needs the node master; create it as external until that is in place")
		return
	}

	address := strings.TrimSpace(body.Address)
	if address == "" {
		fail(w, http.StatusBadRequest, "an external server needs ip:port")
		return
	}

	for _, surface := range body.Surfaces {
		if strings.TrimSpace(surface.ID) == "" {
			fail(w, http.StatusBadRequest, "every surface needs a name")
			return
		}
	}

	id := uniqueInstanceID(body.Name)
	node := nodes.Node{
		ID:       id,
		Name:     body.Name,
		Kind:     "custom",
		External: true,
		Address:  address,
		Research: body.research("none"),
		Editor:   body.Editor,
		Surfaces: body.Surfaces,
	}

	registry.Add(node)
	saveInstances()
	log.Printf("instances: added external %q at %s", node.Name, node.Address)
	pushTopologySoon()

	WriteResponse(w, instanceView{Node: node, Internal: false})
}

// UpdateInstanceHandler changes one instance. Renaming and re-addressing are free; turning
// hosting on or off is a lifecycle decision and is refused while the game runs.
func UpdateInstanceHandler(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["instance"]
	node, known := registry.Get(id)
	if !known {
		fail(w, http.StatusNotFound, "no instance called %q", id)
		return
	}

	var body instanceRequest
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}

	if name := strings.TrimSpace(body.Name); name != "" {
		node.Name = name
	}
	if address := strings.TrimSpace(body.Address); address != "" {
		node.Address = address
	}
	if body.Research != "" {
		node.Research = body.research(node.Research)
	}
	node.Editor = body.Editor
	if body.Surfaces != nil {
		node.Surfaces = body.Surfaces
	}

	if body.Internal != nil {
		external := !*body.Internal
		if external != node.External {
			// Taking a hosted instance away from the manager is only safe once its game is
			// stopped; the other direction has nothing to stop, but needs a node to control.
			if external && isRunning(id) {
				fail(w, http.StatusConflict, "stop %s before changing whether it is hosted", node.Name)
				return
			}
			if !external && node.API == "" {
				fail(w, http.StatusConflict,
					"there is no hosted instance at %s to control; start it externally or provision it first", node.Address)
				return
			}
			node.External = external
			if external {
				setExpected(id, "")
			} else {
				setExpected(id, "stopped")
			}
		}
	}

	registry.Add(node)
	saveInstances()
	pushTopologySoon()

	WriteResponse(w, instanceView{Node: node, Internal: !node.External, Expected: expectedFor(id)})
}

// DeleteInstanceHandler removes a custom server. A planet, space or external instance is not
// a thing to delete: the core six are the fleet, and an external one has no files here.
func DeleteInstanceHandler(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["instance"]
	node, known := registry.Get(id)
	if !known {
		fail(w, http.StatusNotFound, "no instance called %q", id)
		return
	}
	if node.Kind != "custom" {
		fail(w, http.StatusConflict, "%s is part of the fleet's core and cannot be deleted", node.Name)
		return
	}
	if isRunning(id) {
		fail(w, http.StatusConflict, "stop %s before deleting it", node.Name)
		return
	}

	if !registry.Remove(id) {
		fail(w, http.StatusNotFound, "no instance called %q", id)
		return
	}
	setExpected(id, "")
	saveInstances()
	log.Printf("instances: removed %s", id)
	pushTopologySoon()

	WriteResponse(w, map[string]string{"removed": id})
}
