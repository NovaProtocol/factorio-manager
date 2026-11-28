package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// The manager's only way to reach a server.
//
// The manager runs no Factorio and opens no RCON connection: everything it knows
// about a game it learned from a node over HTTP. That is what keeps RCON in one
// place per server, and it is why this package is the whole of the manager's
// knowledge that servers exist at all.

type Node struct {
	ID      string `json:"id"`      // "nauvis"
	Name    string `json:"name"`    // "Nauvis Server", or the custom server's button label
	API     string `json:"api"`     // "http://fmp_nauvis:8080"; empty for an external instance
	Address string `json:"address"` // the address a *client* dials
	Kind    string `json:"kind"`    // "planet", "space" or "custom"

	// External means this manager does not host the instance and never contacts it. It is a
	// destination and a map button: the manager assumes something exists at Address and
	// assumes it works. A dedicated nauvis on another machine is this.
	External bool `json:"external,omitempty"`

	// Research is how an instance relates to the fleet's shared tree: sync (planets),
	// copy (import once), all (unlock everything), none (independent). A custom instance
	// is never a source; the manager ignores its report.
	Research string `json:"research,omitempty"`

	// Editor gives joining players the editor controller on this instance. A sandbox
	// wants it; a planet does not.
	Editor bool `json:"editor,omitempty"`

	// Version is the build this instance is kept on. The manager sends it when it starts
	// the server, and the node fetches that build if it does not have it. Empty means the
	// fleet's selected version, and that is what a new instance starts with.
	Version string `json:"version,omitempty"`

	// Surfaces are the surfaces this instance owns. A planet has one, a custom instance
	// may have several, and the space instance's list is its platforms (reported, not
	// declared). The topology carries the names so the mod knows what is its own.
	Surfaces []Surface `json:"surfaces,omitempty"`
}

// Surface is one surface an instance owns, and -- for a custom surface created by the
// manager -- the form its generation was described with. Generation stays raw: the manager
// passes it through and the mod is the thing that applies it.
type Surface struct {
	ID         string         `json:"id"`
	Name       string         `json:"name,omitempty"`
	Kind       string         `json:"kind,omitempty"` // planet | platform | custom
	Primary    bool           `json:"primary,omitempty"`
	Generation map[string]any `json:"generation,omitempty"`
}

// Health is what a node says about its own process. It never touches RCON, so it
// answers even when the game is wedged.
type Health struct {
	Instance      string `json:"instance"`
	Name          string `json:"name"`
	Running       bool   `json:"running"`
	Version       string `json:"version"`
	PID           int    `json:"pid"`
	UptimeSec     int    `json:"uptime_seconds"`
	GamePort      int    `json:"game_port"`
	RCONPort      int    `json:"rcon_port"`
	LuaUDPPort    int    `json:"lua_udp_port"`
	Identified    bool   `json:"identified"`
	CacheAgeSec   int    `json:"cache_age_seconds"`
	InstalledMods []Mod  `json:"installed_mods"`

	// The base game's own version, which the mod portal compares a release against.
	BaseModVersion string `json:"base_mod_version,omitempty"`
}

// State is the node's cached picture of the game inside it.
type State struct {
	Instance    string     `json:"instance"`
	Running     bool       `json:"running"`
	Version     string     `json:"version"`
	RefreshedAt time.Time  `json:"refreshed_at"`
	Research    *Research  `json:"research"`
	Telemetry   *Telemetry `json:"telemetry"`
	Events      int        `json:"events_pending"`
	LastError   string     `json:"last_error"`
}

type Telemetry struct {
	Tick         uint64   `json:"tick"`
	Players      []Player `json:"players"`
	UPSTarget    float64  `json:"ups_target"`
	Destinations int      `json:"destinations"`
	Paused       bool     `json:"paused"`

	// What the game is actually getting, measured by the node between two housekeeping
	// passes. UPSTarget is what the speed asks for; this is what the machine manages.
	UPS *float64 `json:"ups,omitempty"`

	// The Factorio process's resident and peak memory, sampled by the node from /proc.
	RSSMiB  float64 `json:"rss_mib,omitempty"`
	PeakMiB float64 `json:"peak_mib,omitempty"`

	// The players whose *body* this world holds -- its save has their character -- whether or
	// not they are connected. A body's home is stated by the world that owns it.
	Bodies []string `json:"bodies,omitempty"`

	// The simulation speed the mod reports, which is the game's own game.speed.
	Speed *float64 `json:"speed,omitempty"`
}

type Player struct {
	Name    string `json:"name"`
	Admin   bool   `json:"admin"`
	Viewing bool   `json:"viewing"`
	Surface string `json:"viewing_surface"`
	// Whether that world holds the player's body. The mod reports it; the manager does not
	// infer a body from who is not in remote view, which every join used to look like.
	HasBody bool `json:"has_body"`
}

// FileEntry is one file in a node's saves directory.
type FileEntry struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	IsDir   bool      `json:"is_dir"`
	ModTime time.Time `json:"mod_time"`
}

// ModEntry is one mod, as its own info.json describes it.
type ModEntry struct {
	File            string   `json:"file"`
	Name            string   `json:"name"`
	Version         string   `json:"version"`
	Title           string   `json:"title"`
	Author          string   `json:"author"`
	FactorioVersion string   `json:"factorio_version"`
	Dependencies    []string `json:"dependencies"`
	Enabled         bool     `json:"enabled"`
}

type Research struct {
	Instance   string   `json:"instance"`
	Researched []string `json:"researched"`
	Current    string   `json:"current"`
	Progress   float64  `json:"progress"`
	// Level of the current research: an infinite one advances without changing its name.
	Level int    `json:"level"`
	Tick  uint64 `json:"tick"`
	// Every level-based technology this server has, and its level.
	Levels map[string]int `json:"levels,omitempty"`
	// Which of those this server can take a write for.
	Ready map[string]bool `json:"levels_ready,omitempty"`
}

type Event struct {
	Kind    string `json:"kind"`
	Player  string `json:"player"`
	Surface string `json:"surface"`
	Body    string `json:"body"`
	Tech    string `json:"tech"`
	Tick    uint64 `json:"tick"`
	// Target is the instance a player chose on the map, for a "connect" event.
	Target string `json:"target,omitempty"`
}

type Mod struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	URL     string `json:"url,omitempty"`
}

// How long each class of call is allowed to take.
//
// A read that cannot answer quickly should be retried by the poller, while a start
// legitimately takes minutes -- it can include downloading a Factorio build -- so
// the two cannot share one timeout.
const (
	ReadTimeout      = 15 * time.Second
	WriteTimeout     = 2 * time.Minute
	LifecycleTimeout = 11 * time.Minute
)

type Registry struct {
	mu    sync.RWMutex
	order []Node
	index map[string]Node
	// No client timeout: every call sets its own deadline, because a start and a
	// state read have nothing in common.
	client *http.Client
}

func NewRegistry(list []Node) *Registry {
	index := make(map[string]Node, len(list))
	for _, node := range list {
		index[node.ID] = node
	}

	sorted := append([]Node(nil), list...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

	return &Registry{
		order:  sorted,
		index:  index,
		client: &http.Client{},
	}
}

func (r *Registry) List() []Node {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]Node(nil), r.order...)
}

func (r *Registry) Get(id string) (Node, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	node, ok := r.index[id]
	return node, ok
}

// Hosted is every instance this manager actually runs. External instances are destinations
// and map buttons, not things to poll, start or push to.
func (r *Registry) Hosted() []Node {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]Node, 0, len(r.order))
	for _, node := range r.order {
		if !node.External {
			out = append(out, node)
		}
	}
	return out
}

// Add inserts or replaces one instance and keeps the order stable for signatures.
func (r *Registry) Add(node Node) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, known := r.index[node.ID]; !known {
		r.order = append(r.order, node)
	} else {
		for i := range r.order {
			if r.order[i].ID == node.ID {
				r.order[i] = node
				break
			}
		}
	}
	r.index[node.ID] = node
	sort.Slice(r.order, func(i, j int) bool { return r.order[i].ID < r.order[j].ID })
}

// Remove drops one instance. The caller decides whether its files go too.
func (r *Registry) Remove(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, known := r.index[id]; !known {
		return false
	}
	delete(r.index, id)

	kept := r.order[:0]
	for _, node := range r.order {
		if node.ID != id {
			kept = append(kept, node)
		}
	}
	r.order = kept
	return true
}

// IDs is the node set as a sorted list, which is what a stable signature is built
// from.
func (r *Registry) IDs() []string {
	out := make([]string, 0, len(r.order))
	for _, node := range r.order {
		out = append(out, node.ID)
	}
	return out
}

// topology is what a node needs to hand to its mod: every server's id, name and the
// address a client dials. Addresses come from the manager because no single server
// knows them.
func (r *Registry) Topology() map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, node := range r.List() {
		// The kind travels with the topology because a node has to know which of these
		// is a planet: only a planet has a surface it can create, and its platforms are
		// built rather than created. The surface names are how a server knows which
		// surfaces are its own now that no fake copies exist.
		entry := map[string]any{
			"name": node.Name, "address": node.Address, "kind": node.Kind,
		}

		// An external instance is a destination and a map button. Its surfaces, its editor
		// and its research belong to the machine running it, so nothing here claims them.
		if node.External {
			out[node.ID] = entry
			continue
		}

		if node.Editor {
			entry["editor"] = true
		}

		// A planet declared without a surface list still owns its planet. Synthesising it
		// keeps an older seed working: the mod falls back to the instance id anyway, and the
		// interface should show the same thing the mod does.
		surfaces := node.Surfaces
		if len(surfaces) == 0 && node.Kind == "planet" {
			surfaces = []Surface{{ID: node.ID, Kind: "planet", Primary: true}}
		}

		if len(surfaces) > 0 {
			kept := make([]Surface, 0, len(surfaces))
			for _, surface := range surfaces {
				if surface.ID == "" {
					continue
				}
				kept = append(kept, surface)
				if surface.Primary {
					entry["primary"] = surface.ID
				}
			}
			// Whole surfaces, not only names: a custom surface's generation form is what
			// lets its instance create it, and that is the manager's declaration to carry.
			entry["surfaces"] = kept
		}

		out[node.ID] = entry
	}
	return out
}

// call runs one request against a node and hands back the response, untouched, so
// a caller that is streaming a save does not buffer it first.
func (r *Registry) call(node Node, method, path string, body io.Reader, contentType string, timeout time.Duration) (*http.Response, error) {
	url := strings.TrimSuffix(node.API, "/") + path

	ctx, cancel := context.WithTimeout(context.Background(), timeout)

	request, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		cancel()
		return nil, err
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response, err := r.client.Do(request)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("%s %s: %w", node.ID, path, err)
	}

	// The body closes the context with it, so a caller that streams still releases
	// the deadline.
	response.Body = &cancelOnClose{ReadCloser: response.Body, cancel: cancel}
	return response, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// Read runs a read-only call and decodes it.
func (r *Registry) Read(node Node, path string, into any) error {
	response, err := r.call(node, http.MethodGet, path, nil, "", ReadTimeout)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode >= 300 {
		return nodeError(response)
	}

	if into == nil {
		return nil
	}
	return json.NewDecoder(response.Body).Decode(into)
}

// Post runs a call that changes something, decoding the answer.
func (r *Registry) Post(node Node, path string, payload any, into any, timeout time.Duration) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	response, err := r.call(node, http.MethodPost, path, bytes.NewReader(body), "application/json", timeout)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode >= 300 {
		return nodeError(response)
	}

	if into == nil {
		return nil
	}

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	return json.Unmarshal(raw, into)
}

// Put streams a body at a node without holding it in memory.
func (r *Registry) Put(node Node, path string, body io.Reader, into any, timeout time.Duration) error {
	response, err := r.call(node, http.MethodPut, path, body, "application/octet-stream", timeout)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode >= 300 {
		return nodeError(response)
	}
	if into == nil {
		return nil
	}
	return json.NewDecoder(response.Body).Decode(into)
}

// Stream passes a node's response straight through, for a save or an archive that
// has no business being buffered by the manager on its way past.
func (r *Registry) Stream(node Node, path string, timeout time.Duration) (*http.Response, error) {
	response, err := r.call(node, http.MethodGet, path, nil, "", timeout)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 300 {
		defer response.Body.Close()
		return nil, nodeError(response)
	}
	return response, nil
}

func (r *Registry) Delete(node Node, path string, timeout time.Duration) error {
	response, err := r.call(node, http.MethodDelete, path, nil, "", timeout)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode >= 300 {
		return nodeError(response)
	}
	return nil
}

// nodeError turns a node's own error body into something worth logging.
func nodeError(response *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 4096))

	var body map[string]string
	if err := json.Unmarshal(raw, &body); err == nil {
		if message, ok := body["error"]; ok && message != "" {
			return fmt.Errorf("%s", message)
		}
	}

	return fmt.Errorf("%s: %s", response.Status, strings.TrimSpace(string(raw)))
}

// Health is the manager's liveness read, and the one call whose failure is
// expected rather than exceptional: a node with no container behind it is a state
// the board has to show, not an error to report.
func (r *Registry) Health(node Node) (Health, error) {
	var health Health
	err := r.Read(node, "/health", &health)
	return health, err
}

func (r *Registry) State(node Node) (State, error) {
	var state State
	err := r.Read(node, "/state", &state)
	return state, err
}

func (r *Registry) Events(node Node) ([]Event, error) {
	var events []Event
	err := r.Read(node, "/events", &events)
	return events, err
}

// Follow opens a stream that is meant never to end, and so carries no deadline of
// its own: it finishes when the node does, or when the caller closes the body.
func (r *Registry) Follow(node Node, path string) (*http.Response, error) {
	request, err := http.NewRequest(http.MethodGet, strings.TrimSuffix(node.API, "/")+path, nil)
	if err != nil {
		return nil, err
	}

	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", node.ID, path, err)
	}

	if response.StatusCode >= 300 {
		defer response.Body.Close()
		return nil, nodeError(response)
	}

	return response, nil
}
