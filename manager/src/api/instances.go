package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/bootstrap"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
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
			// An external instance cannot own surfaces, research or an editor mode. Older
			// files may still carry them from before that was enforced, so the file is
			// brought into line once at load rather than trusted.
			if cleanExternalInstances(list) {
				if err := writeInstances(list); err != nil {
					log.Printf("instances: could not clean %s: %v", instancesFile, err)
				}
			}
			log.Printf("instances: %d loaded from %s", len(list), instancesFile)
			return list
		}
		log.Printf("instances: %s is unreadable, seeding from SERVERS_JSON", instancesFile)
	}

	cleanExternalInstances(seed)

	if err := writeInstances(seed); err != nil {
		log.Printf("instances: could not seed %s: %v", instancesFile, err)
	}
	return seed
}

// cleanExternalInstances drops the controls an external instance cannot have, and reports
// whether it changed anything.
func cleanExternalInstances(list []nodes.Node) bool {
	changed := false
	for i := range list {
		if !list[i].External {
			continue
		}
		if list[i].Research == "" && !list[i].Editor && list[i].Surfaces == nil {
			continue
		}
		list[i].Research = ""
		list[i].Editor = false
		list[i].Surfaces = nil
		changed = true
	}
	return changed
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
	safego.Go("a topology push", pushTopology)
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
		surfaces, err := normaliseSurfaces(body.Surfaces)
		if err != nil {
			fail(w, http.StatusBadRequest, "%s", err)
			return
		}
		body.Surfaces = surfaces

		// A custom instance is a sink. It may copy the fleet's tree or unlock everything, but it
		// is never a source, so `sync` is not a mode it can have.
		mode, err := customResearchMode(body.Research)
		if err != nil {
			fail(w, http.StatusBadRequest, "%s", err)
			return
		}
		body.Research = mode

		node, err := provisionInstance(body)
		if err != nil {
			fail(w, http.StatusBadGateway, "%s", err)
			return
		}

		registry.Add(node)
		setExpected(node.ID, "stopped")
		saveInstances()
		log.Printf("instances: provisioned %q at %s (api %s)", node.Name, node.Address, node.API)
		pushTopologySoon()

		WriteResponse(w, instanceView{Node: node, Internal: true, Expected: "stopped"})
		return
	}

	address := strings.TrimSpace(body.Address)
	if address == "" {
		fail(w, http.StatusBadRequest, "an external server needs ip:port")
		return
	}

	// An external instance is a destination and a map button, nothing more. Its surfaces,
	// research and editor are the other machine's business: the manager never sees the game,
	// so holding any of them here would be a claim it cannot keep.
	id := uniqueInstanceID(body.Name)
	node := nodes.Node{
		ID:       id,
		Name:     body.Name,
		Kind:     "custom",
		External: true,
		Address:  address,
	}

	registry.Add(node)
	saveInstances()
	log.Printf("instances: added external %q at %s", node.Name, node.Address)
	pushTopologySoon()

	WriteResponse(w, instanceView{Node: node, Internal: false})
}

// customResearchMode is the one place a custom instance's mode is validated. It may import
// (copy once), unlock everything (all), or stay independent (none); it may never sync, because
// that would make a sandbox a source for the fleet's tree.
func customResearchMode(mode string) (string, error) {
	switch mode {
	case "":
		return "none", nil
	case "none", "copy", "all":
		return mode, nil
	case "sync":
		return "", fmt.Errorf("a custom server never syncs the fleet's research; choose none, copy or all")
	default:
		return "", fmt.Errorf("unknown research mode %q; choose none, copy or all", mode)
	}
}

// normaliseSurfaces checks the declaration and makes the first surface primary when none is.
// A custom instance with no surface has nowhere for its players to stand.
func normaliseSurfaces(surfaces []nodes.Surface) ([]nodes.Surface, error) {
	if len(surfaces) == 0 {
		return nil, fmt.Errorf("a custom server needs at least one surface")
	}

	seen := map[string]bool{}
	hasPrimary := false
	for i := range surfaces {
		id := strings.TrimSpace(surfaces[i].ID)
		if id == "" {
			return nil, fmt.Errorf("every surface needs a name")
		}
		if seen[id] {
			return nil, fmt.Errorf("surface %q appears twice", id)
		}
		seen[id] = true
		surfaces[i].ID = id
		if surfaces[i].Name == "" {
			surfaces[i].Name = id
		}
		if surfaces[i].Primary {
			hasPrimary = true
		}
	}
	if !hasPrimary {
		surfaces[0].Primary = true
	}

	return surfaces, nil
}

// provisionInstance asks the node master to create a hosted instance and turns its answer
// into a fleet entry.
//
// The master owns the ports and the directories; the manager must not invent them. The API
// it hands back is a loopback URL, because the master cannot know the name this manager
// reaches it by, so only the port is taken and the master's own host is used.
func provisionInstance(body instanceRequest) (nodes.Node, error) {
	node, err := provisionInstanceAs(uniqueInstanceID(body.Name), body.Name)
	if err != nil {
		return nodes.Node{}, err
	}

	node.Research = body.Research
	node.Editor = body.Editor
	node.Surfaces = body.Surfaces
	return node, nil
}

// provisionInstanceAs is the same, on a name chosen by the caller. Restoring a save's
// settings needs the instance id the save was written with, so its entry has somewhere to go.
func provisionInstanceAs(id, name string) (nodes.Node, error) {
	master := strings.TrimSuffix(strings.TrimSpace(bootstrap.GetConfig().NodeMaster), "/")
	if master == "" {
		return nodes.Node{}, fmt.Errorf("hosting a new instance needs NODE_MASTER to point at the node master")
	}

	masterURL, err := url.Parse(master)
	if err != nil || masterURL.Hostname() == "" {
		return nodes.Node{}, fmt.Errorf("NODE_MASTER is not a URL: %q", master)
	}

	encoded, _ := json.Marshal(map[string]string{"id": id, "name": name})

	client := &http.Client{Timeout: 30 * time.Second}
	response, err := client.Post(master+"/instances", "application/json", bytes.NewReader(encoded))
	if err != nil {
		return nodes.Node{}, fmt.Errorf("the node master did not answer: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		var message struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(response.Body).Decode(&message)
		if message.Error == "" {
			message.Error = response.Status
		}
		return nodes.Node{}, fmt.Errorf("the node master refused %s: %s", id, message.Error)
	}

	var answer struct {
		ID       string `json:"id"`
		API      string `json:"api"`
		GamePort int    `json:"game_port"`
	}
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		return nodes.Node{}, fmt.Errorf("the node master answered with something else: %w", err)
	}

	api, err := url.Parse(answer.API)
	if err != nil || api.Port() == "" {
		return nodes.Node{}, fmt.Errorf("the node master did not name an api port")
	}

	return nodes.Node{
		ID:      answer.ID,
		Name:    name,
		Kind:    "custom",
		API:     fmt.Sprintf("%s://%s:%s", masterURL.Scheme, masterURL.Hostname(), api.Port()),
		Address: fmt.Sprintf("%s:%d", fleetAddressHost(), answer.GamePort),
		Version: currentFleetVersion(),
	}, nil
}

// fleetAddressHost is the host players already dial the fleet on: the first core instance's
// address, without its port. A new instance is on the same machine, so it shares the host.
func fleetAddressHost() string {
	for _, node := range registry.List() {
		if node.Address == "" {
			continue
		}
		if host, _, err := net.SplitHostPort(node.Address); err == nil && host != "" {
			return host
		}
	}
	return "127.0.0.1"
}

// reconcileWithMaster takes the hosted instances' API addresses from the node master.
//
// The master allocates the port; the manager must not guess it. It also adopts an instance
// the master knows and this manager does not, which is what a custom instance created before
// the manager's own state was lost looks like. An external entry is left alone: it is not the
// master's to describe.
func reconcileWithMaster() {
	master := strings.TrimSuffix(strings.TrimSpace(bootstrap.GetConfig().NodeMaster), "/")
	if master == "" {
		return
	}

	masterURL, err := url.Parse(master)
	if err != nil || masterURL.Hostname() == "" {
		log.Printf("instances: NODE_MASTER is not a URL: %q", master)
		return
	}

	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Get(master + "/instances")
	if err != nil {
		log.Printf("instances: node master not reachable (%v); using SERVERS_JSON", err)
		return
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		log.Printf("instances: node master answered %s; using SERVERS_JSON", response.Status)
		return
	}

	var list []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		API      string `json:"api"`
		GamePort int    `json:"game_port"`
	}
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		log.Printf("instances: node master answered with something else: %v", err)
		return
	}

	changed := false
	for _, record := range list {
		api, err := url.Parse(record.API)
		if err != nil || api.Port() == "" {
			continue
		}
		endpoint := fmt.Sprintf("%s://%s:%s", masterURL.Scheme, masterURL.Hostname(), api.Port())

		if node, known := registry.Get(record.ID); known {
			if node.External || node.API == endpoint {
				continue
			}
			node.API = endpoint
			registry.Add(node)
			changed = true
			continue
		}

		registry.Add(nodes.Node{
			ID:       record.ID,
			Name:     record.Name,
			Kind:     "custom",
			API:      endpoint,
			Address:  fmt.Sprintf("%s:%d", fleetAddressHost(), record.GamePort),
			Research: "none",
			Version:  currentFleetVersion(),
		})
		changed = true
		log.Printf("instances: adopted %s from the node master", record.ID)
	}

	if changed {
		saveInstances()
	}
}

// deprovisionInstance removes a hosted instance through the master: it stops the game if it
// is somehow still up and deletes the instance's directory. A 404 means it was already gone,
// which is the state the caller wants, not a failure.
func deprovisionInstance(id string) error {
	master := strings.TrimSuffix(strings.TrimSpace(bootstrap.GetConfig().NodeMaster), "/")
	if master == "" {
		return fmt.Errorf("this manager has no NODE_MASTER, so it cannot remove a hosted instance")
	}

	client := &http.Client{Timeout: 60 * time.Second}
	request, err := http.NewRequest(http.MethodDelete,
		master+"/instances/"+url.PathEscape(id)+"?force=true&purge=true", nil)
	if err != nil {
		return err
	}

	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("the node master did not answer: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusNotFound {
		return nil
	}
	if response.StatusCode != http.StatusOK {
		var message struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(response.Body).Decode(&message)
		if message.Error == "" {
			message.Error = response.Status
		}
		return fmt.Errorf("the node master refused to remove %s: %s", id, message.Error)
	}

	return nil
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
				// Perfectly external: this manager does not own its game, so everything it
				// held for it while hosted is dropped rather than left as dead state.
				node.Research = ""
				node.Editor = false
				node.Surfaces = nil
				clearStoredSpeed(id)
				setExpected(id, "")
			} else {
				setExpected(id, "stopped")
			}
		}
	}

	// Everything below is control, and an external instance is not controlled: its research,
	// surfaces and editor are the other machine's, so a request naming them changes nothing.
	if !node.External {
		if body.Research != "" {
			if node.Kind == "custom" {
				mode, err := customResearchMode(body.Research)
				if err != nil {
					fail(w, http.StatusBadRequest, "%s", err)
					return
				}
				if node.Research != mode {
					node.Research = mode
					resetResearchSeed(node.ID)
				}
			} else if node.Research != body.Research {
				// A core instance is a planet and may sync; the mode is still a change worth
				// re-seeding for, because an instance that was copied once should not stay
				// suppressed if its mode is later changed.
				node.Research = body.Research
				resetResearchSeed(node.ID)
			}
		}
		node.Editor = body.Editor
		if body.Surfaces != nil {
			surfaces, err := normaliseSurfaces(body.Surfaces)
			if err != nil {
				fail(w, http.StatusBadRequest, "%s", err)
				return
			}
			node.Surfaces = surfaces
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
	// An external instance is assumed running (the manager never sees it), so "running"
	// cannot be a reason to refuse deleting the entry. A hosted one is stopped first: the
	// instance is going away, so there is nothing worth making the owner stop by hand for.
	if !node.External {
		if isRunning(id) {
			if err := registry.Post(node, "/kill", map[string]string{}, nil, nodes.WriteTimeout); err != nil {
				fail(w, http.StatusBadGateway, "could not stop %s before deleting it: %s", node.Name, err)
				return
			}
			setExpected(id, "stopped")
		}
		if err := deprovisionInstance(id); err != nil {
			fail(w, http.StatusBadGateway, "%s", err)
			return
		}
	}

	if !registry.Remove(id) {
		fail(w, http.StatusNotFound, "no instance called %q", id)
		return
	}

	// The instance's own world and runtime files belong to the active profile. Deleting
	// the instance deletes them; other profiles are untouched.
	_ = os.Remove(filepath.Join(profileSavesDir(), id+".zip"))
	_ = os.RemoveAll(filepath.Join(activeProfile().RuntimeDir, id))
	setExpected(id, "")
	resetResearchSeed(id)
	saveInstances()
	log.Printf("instances: removed %s", id)
	pushTopologySoon()

	WriteResponse(w, map[string]string{"removed": id})
}
