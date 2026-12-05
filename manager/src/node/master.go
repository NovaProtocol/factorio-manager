package node

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// The node master: one process, many Factorio instances.
//
// The node binary already encapsulates one instance -- its process, its RCON connection, its
// files, its logs. The master runs N of those, each with its own loop and its own HTTP server,
// and hands the manager the API address of each. That is what lets the fleet grow without
// editing compose: a new instance is a directory, a port and a record.
//
// Each instance keeps the API it always had, just on its own port, so nothing inside a node
// had to become multi-tenant. The manager reaches it exactly as it reaches a single instance.

// instanceRecord is one instance as the master persists it. The ports are allocated once and
// then never move: a save, a mod set and a manager all refer to them.
type instanceRecord struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	GamePort int    `json:"game_port"`
	RCONPort int    `json:"rcon_port"`
	APIPort  int    `json:"api_port"`
}

type Master struct {
	mu        sync.Mutex
	base      Config
	root      string
	stateFile string
	records   map[string]*instanceRecord
	nodes     map[string]*Node
	servers   map[string]*http.Server
}

func NewMaster(cfg Config) *Master {
	m := &Master{
		base:      cfg,
		root:      cfg.FleetRoot,
		stateFile: filepath.Join(cfg.StateDir, "instances.json"),
		records:   map[string]*instanceRecord{},
		nodes:     map[string]*Node{},
		servers:   map[string]*http.Server{},
	}

	list := m.loadRecords(cfg)
	for _, record := range list {
		m.records[record.ID] = record
	}
	return m
}

// loadRecords reads the persisted fleet, falling back to INSTANCES_JSON on the first start.
func (m *Master) loadRecords(cfg Config) []*instanceRecord {
	if raw, err := os.ReadFile(m.stateFile); err == nil {
		var list []*instanceRecord
		if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
			log.Printf("master: %d instances loaded from %s", len(list), m.stateFile)
			return list
		}
		log.Printf("master: %s is unreadable, seeding from INSTANCES_JSON", m.stateFile)
	}

	if strings.TrimSpace(cfg.InstancesJSON) == "" {
		return nil
	}

	var list []*instanceRecord
	if err := json.Unmarshal([]byte(cfg.InstancesJSON), &list); err != nil {
		log.Fatalf("INSTANCES_JSON is not valid JSON: %v", err)
	}

	m.fillPorts(list)
	if err := m.writeRecords(list); err != nil {
		log.Printf("master: could not seed %s: %v", m.stateFile, err)
	}
	return list
}

// fillPorts allocates anything the seed left out, and refuses a duplicate.
func (m *Master) fillPorts(list []*instanceRecord) {
	used := map[int]bool{}

	// Ports already in the fleet are not free, even when the list being allocated is a single
	// new instance.
	for _, existing := range m.records {
		for _, port := range []int{existing.GamePort, existing.RCONPort, existing.APIPort} {
			if port != 0 {
				used[port] = true
			}
		}
	}

	for _, record := range list {
		for _, port := range []int{record.GamePort, record.RCONPort, record.APIPort} {
			if port != 0 {
				used[port] = true
			}
		}
	}

	next := func(base int) int {
		for port := base; port < base+100; port++ {
			if !used[port] {
				used[port] = true
				return port
			}
		}
		return 0
	}

	for _, record := range list {
		if record.GamePort == 0 {
			record.GamePort = next(m.base.GamePortBase)
		}
		if record.RCONPort == 0 {
			record.RCONPort = next(m.base.RCONPortBase)
		}
		if record.APIPort == 0 {
			record.APIPort = next(m.base.APIPortBase)
		}
	}
}

func (m *Master) writeRecords(list []*instanceRecord) error {
	sorted := append([]*instanceRecord(nil), list...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

	encoded, err := json.MarshalIndent(sorted, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.stateFile), 0o755); err != nil {
		return err
	}
	return os.WriteFile(m.stateFile, encoded, 0o644)
}

// save persists the current fleet. Called with the lock held or from a handler that has it.
func (m *Master) save() {
	list := make([]*instanceRecord, 0, len(m.records))
	for _, record := range m.records {
		list = append(list, record)
	}
	if err := m.writeRecords(list); err != nil {
		log.Printf("master: could not write %s: %v", m.stateFile, err)
	}
}

// instanceConfig is one instance's copy of the master's configuration.
func (m *Master) instanceConfig(record *instanceRecord) Config {
	cfg := m.base
	cfg.Instance = record.ID
	cfg.ServerName = record.Name
	cfg.GamePort = record.GamePort
	cfg.RCONPort = record.RCONPort
	cfg.APIAddr = fmt.Sprintf("0.0.0.0:%d", record.APIPort)
	cfg.FactorioDir = filepath.Join(m.root, record.ID)
	cfg.ProfileRoot = m.base.ProfileRoot
	cfg.StateDir = filepath.Join(cfg.FactorioDir, "state")
	// The manager starts instances; a master that started six games on boot would be six
	// games nobody asked for.
	cfg.Autostart = false
	return cfg
}

// startInstance creates the directories and starts one instance's loop and HTTP server.
func (m *Master) startInstance(record *instanceRecord) {
	cfg := m.instanceConfig(record)

	// Only the install and the node's own state live here. Saves, mods, config and
	// settings belong to the active profile, which is shared by every instance.
	for _, dir := range []string{cfg.FactorioDir, cfg.StateDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Printf("master: could not create %s: %v", dir, err)
			return
		}
	}

	// Bind before returning: the manager's first poll should find the instance, not race
	// the listener.
	listener, err := net.Listen("tcp", cfg.APIAddr)
	if err != nil {
		log.Printf("master: %s cannot bind %s: %v", record.ID, cfg.APIAddr, err)
		return
	}

	node, server := newNodeServer(cfg)
	m.nodes[record.ID] = node
	m.servers[record.ID] = server

	safego.Go("instance "+record.ID, func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("[%s] API stopped: %v", record.ID, err)
		}
	})

	log.Printf("master: %s is at %s (game %d, rcon %d)",
		record.ID, cfg.APIAddr, record.GamePort, record.RCONPort)
}

// Start brings up the persisted instances and the master API, then returns. The manager
// owns the process from here, so this cannot block the way a standalone binary would.
func (m *Master) Start() error {
	m.mu.Lock()
	for _, record := range m.records {
		m.startInstance(record)
	}
	m.mu.Unlock()

	listener, err := net.Listen("tcp", m.base.MasterAddr)
	if err != nil {
		return err
	}

	server := &http.Server{
		Handler:           recoverMiddleware(m.masterMux()),
		ReadHeaderTimeout: 10 * time.Second,
	}

	log.Printf("master: %d instance(s), API on %s", len(m.records), m.base.MasterAddr)
	safego.Go("master API", func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("master: API stopped: %v", err)
		}
	})
	return nil
}

func (m *Master) masterMux() *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"running": true, "instances": len(m.records)})
	})

	mux.HandleFunc("GET /instances", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()

		list := make([]map[string]any, 0, len(m.records))
		for _, record := range m.records {
			node := m.nodes[record.ID]
			list = append(list, map[string]any{
				"id": record.ID, "name": record.Name,
				"api":       fmt.Sprintf("http://127.0.0.1:%d", record.APIPort),
				"game_port": record.GamePort, "rcon_port": record.RCONPort,
				"running": node != nil && node.processRunning(),
			})
		}
		sort.Slice(list, func(i, j int) bool { return list[i]["id"].(string) < list[j]["id"].(string) })
		writeJSON(w, http.StatusOK, list)
	})

	mux.HandleFunc("POST /instances", func(w http.ResponseWriter, r *http.Request) {
		var record instanceRecord
		if err := decode(r, &record); err != nil {
			errorJSON(w, http.StatusBadRequest, fmt.Errorf("an instance body is required"))
			return
		}
		record.ID = strings.TrimSpace(record.ID)
		if record.ID == "" || strings.ContainsAny(record.ID, "/\\ ") {
			errorJSON(w, http.StatusBadRequest, fmt.Errorf("an instance needs a simple id"))
			return
		}
		if record.Name == "" {
			record.Name = record.ID + " Server"
		}

		m.mu.Lock()
		defer m.mu.Unlock()

		if _, exists := m.records[record.ID]; exists {
			errorJSON(w, http.StatusConflict, fmt.Errorf("%s already exists", record.ID))
			return
		}

		m.fillPorts([]*instanceRecord{&record})
		if record.GamePort == 0 || record.RCONPort == 0 || record.APIPort == 0 {
			errorJSON(w, http.StatusConflict, fmt.Errorf("no free port for %s", record.ID))
			return
		}

		m.records[record.ID] = &record
		m.save()
		m.startInstance(&record)

		writeJSON(w, http.StatusOK, map[string]any{
			"id": record.ID, "name": record.Name,
			"api":       fmt.Sprintf("http://127.0.0.1:%d", record.APIPort),
			"game_port": record.GamePort, "rcon_port": record.RCONPort,
		})
	})

	mux.HandleFunc("DELETE /instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		force := r.URL.Query().Get("force") == "true"
		purge := r.URL.Query().Get("purge") == "true"

		m.mu.Lock()
		defer m.mu.Unlock()

		if _, known := m.records[id]; !known {
			errorJSON(w, http.StatusNotFound, fmt.Errorf("no instance called %q", id))
			return
		}

		node := m.nodes[id]
		if node != nil && node.processRunning() {
			if !force {
				errorJSON(w, http.StatusConflict, fmt.Errorf("%s is running; stop it or pass force", id))
				return
			}
			_, err := node.submit("delete "+id, 2*time.Minute, func() (any, error) {
				return nil, node.stop()
			})
			if err != nil {
				log.Printf("master: could not stop %s: %v", id, err)
			}
		}

		if server := m.servers[id]; server != nil {
			_ = server.Close()
		}
		delete(m.nodes, id)
		delete(m.servers, id)
		delete(m.records, id)
		m.save()

		if purge {
			dir := filepath.Join(m.root, id)
			if err := os.RemoveAll(dir); err != nil {
				log.Printf("master: could not purge %s: %v", dir, err)
			}
		}

		log.Printf("master: removed %s (purge=%v)", id, purge)
		writeJSON(w, http.StatusOK, map[string]string{"removed": id})
	})

	return mux
}
