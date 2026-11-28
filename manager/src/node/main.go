package node

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A node: the API for one Factorio server, in its own container.
//
//	the node     knows everything about ONE server -- its process, its version,
//	             its files, its RCON connection, its health -- and nothing about
//	             the others.
//	the manager  knows all of them, and is left with the interplanetary work:
//	             where a body is, where the next hop goes, and the saves as one
//	             artefact.
//	the mod      knows only what Lua can see.
//
// Everything that reaches into the game goes through one loop (loop.go), and the
// manager reads cached state rather than causing work (state.go).

type Config struct {
	Instance    string
	ServerName  string
	GamePort    int
	RCONPort    int
	RCONPass    string
	FactorioDir string
	ProfileRoot string
	CacheDir    string
	StateDir    string
	Version     string
	APIAddr     string
	PollEvery   time.Duration
	LogRingSize int
	Autostart   bool
	MapSeed     string

	// Master mode: one process, many instances, each with its own API port and directory.
	// A node with none of these set runs the single instance it always did.
	FleetRoot     string
	InstancesJSON string
	MasterAddr    string
	GamePortBase  int
	RCONPortBase  int
	APIPortBase   int
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if value, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return value
	}
	return fallback
}

func loadConfig() Config {
	cfg := Config{
		Instance:    env("INSTANCE", "unconfigured"),
		ServerName:  env("SERVER_NAME", "Factorio Server"),
		GamePort:    envInt("GAME_PORT", 34197),
		RCONPort:    envInt("RCON_PORT", 27015),
		RCONPass:    os.Getenv("RCON_PASS"),
		FactorioDir: env("FACTORIO_DIR", "/opt/factorio"),
		ProfileRoot: env("PROFILE_ROOT", "/data/profile"),
		CacheDir:    env("FACTORIO_CACHE", "/cache"),
		StateDir:    env("NODE_STATE_DIR", "/opt/node-state"),
		Version:     env("FACTORIO_VERSION", "stable"),
		MapSeed:     os.Getenv("MAP_SEED"),
		APIAddr:     env("API_ADDR", "0.0.0.0:8080"),
		PollEvery:   time.Duration(envInt("POLL_SECONDS", 3)) * time.Second,
		LogRingSize: envInt("LOG_RING_LINES", 2000),
		Autostart:   env("AUTOSTART", "true") == "true",

		FleetRoot:     os.Getenv("FLEET_ROOT"),
		InstancesJSON: os.Getenv("INSTANCES_JSON"),
		MasterAddr:    env("MASTER_ADDR", "0.0.0.0:8080"),
		GamePortBase:  envInt("GAME_PORT_BASE", 34200),
		RCONPortBase:  envInt("RCON_PORT_BASE", 27100),
		APIPortBase:   envInt("API_PORT_BASE", 8081),
	}

	// A poll of zero would spin the loop and a negative one would stop it; neither is a
	// configuration anyone means, so the default wins.
	if cfg.PollEvery <= 0 {
		cfg.PollEvery = 3 * time.Second
	}

	return cfg
}

// setInstanceOnMod tells the mod which server it is. Must be called from the loop.
//
// The reply is checked, not just the error: an RCON round trip succeeds even when
// the Lua inside it did nothing useful, so "no error" is not the same as "the mod
// now knows who it is". The mod routes nobody until this lands, which is the safe
// direction -- a wrong instance sends players to the wrong server -- so it is
// retried on every idle pass until it takes.
func (n *Node) setInstanceOnMod() (string, error) {
	out, err := n.modCall("set_instance", n.instance)
	if err != nil {
		return out, err
	}
	if !strings.Contains(out, n.instance) {
		return out, fmt.Errorf("mod did not take the instance: %q", out)
	}
	return out, nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func errorJSON(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// decode reads a JSON body and is deliberately quiet about an empty one: most of
// these endpoints take an optional body.
func decode(r *http.Request, target any) error {
	if r.Body == nil {
		return nil
	}
	if err := json.NewDecoder(r.Body).Decode(target); err != nil && err != io.EOF {
		return err
	}
	return nil
}

// nodeMux is every route one instance answers.
func nodeMux(node *Node, cfg Config) *http.ServeMux {
	mux := http.NewServeMux()
	registerProcess(mux, node, cfg)
	registerModInterface(mux, node)
	registerFiles(mux, node)
	registerSaves(mux, node)
	registerMods(mux, node)
	registerSettings(mux, node)
	return mux
}

// newNodeServer builds one instance and its HTTP server, without starting either. The master
// and the single-instance path both use this, so an instance is the same thing either way.
func newNodeServer(cfg Config) (*Node, *http.Server) {
	node := NewNode(cfg)
	node.loadDesired()

	// The loop must be running before anything is submitted to it.
	safeGo("the game loop", node.loop)

	server := &http.Server{
		Addr:              cfg.APIAddr,
		Handler:           recoverMiddleware(nodeMux(node, cfg)),
		ReadHeaderTimeout: 10 * time.Second,
	}

	return node, server
}

// serveNode is the single-instance node: one API, one game, as the old compose runs it.
func serveNode(cfg Config) error {
	node, server := newNodeServer(cfg)

	log.Printf("[%s] node listening on %s, game %d, rcon %d, factorio %s",
		cfg.Instance, cfg.APIAddr, cfg.GamePort, cfg.RCONPort, cfg.Version)

	if cfg.Autostart {
		safeGo("autostart", func() {
			// Retried rather than tried once. A node whose first start fails -- a mod set
			// that has not arrived yet, a build still being fetched -- otherwise sits
			// stopped for good, and the fleet with it.
			for attempt := 1; attempt <= 20; attempt++ {
				_, err := node.submit(fmt.Sprintf("autostart %d", attempt), 10*time.Minute, func() (any, error) {
					return nil, node.start(cfg.Version, "")
				})

				if node.processRunning() {
					return
				}

				log.Printf("[%s] autostart attempt %d did not take: %v", cfg.Instance, attempt, err)
				time.Sleep(20 * time.Second)
			}

			log.Printf("[%s] gave up starting after 20 attempts", cfg.Instance)
		})
	}

	// No write timeout: the log stream and the save downloads are long-lived by design.
	return server.ListenAndServe()
}

func registerProcess(mux *http.ServeMux, node *Node, cfg Config) {
	// Health is the node's answer to "is this server working", which is what the
	// manager's board exists to show. It never touches RCON, so it still answers
	// when the game is wedged -- which is when the board most needs to say
	// something.
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, node.health())
	})

	// The cached picture. Every read the manager makes is this, never a game call.
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, node.state.snapshot())
	})

	mux.HandleFunc("GET /version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{
			"requested": cfg.Version,
			"installed": node.installedVersion(),
		})
	})

	// Changing the version here is the alternative to redeploying the stack: the
	// node fetches the build, swaps it in, and starts the server on it.
	mux.HandleFunc("POST /version", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Version string `json:"version"`
		}
		if err := decode(r, &body); err != nil || body.Version == "" {
			errorJSON(w, http.StatusBadRequest, fmt.Errorf("a version is required"))
			return
		}

		value, err := node.submit("upgrade", 10*time.Minute, func() (any, error) {
			wasRunning := node.processRunning()
			if wasRunning {
				if err := node.stop(); err != nil {
					return nil, fmt.Errorf("stopping before upgrade: %w", err)
				}
			}
			if err := node.ensureInstalled(body.Version); err != nil {
				return nil, err
			}
			if wasRunning {
				if err := node.start(body.Version, ""); err != nil {
					return nil, err
				}
			}
			return map[string]string{"installed": node.installedVersion()}, nil
		})
		if err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})

	mux.HandleFunc("POST /start", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Version string `json:"version"`
			Save    string `json:"save"`
		}
		_ = decode(r, &body)

		version := body.Version
		if version == "" {
			version = cfg.Version
		}

		if _, err := node.submit("start", 10*time.Minute, func() (any, error) {
			return nil, node.start(version, body.Save)
		}); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, node.health())
	})

	// Neither a stop nor a kill speaks to the game, and both end without saving. They must
	// act directly rather than wait behind the RCON job queue: a stop queued behind a slow
	// read is a server that keeps running after the interface says it is stopping.
	mux.HandleFunc("POST /kill", func(w http.ResponseWriter, r *http.Request) {
		if err := node.kill(); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, node.health())
	})

	mux.HandleFunc("POST /stop", func(w http.ResponseWriter, r *http.Request) {
		if err := node.stop(); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, node.health())
	})

	mux.HandleFunc("POST /restart", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Version string `json:"version"`
			Save    string `json:"save"`
		}
		_ = decode(r, &body)

		if _, err := node.submit("restart", 10*time.Minute, func() (any, error) {
			if body.Save != "" {
				if node.processRunning() {
					if err := node.stop(); err != nil {
						return nil, err
					}
				}
				if body.Version == "" {
					body.Version = node.installedVersion()
				}
				return nil, node.start(body.Version, body.Save)
			}
			return nil, node.restart(body.Version)
		}); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, node.health())
	})

	// Ask the game to write its save now, so the manager's bundle is current rather
	// than as old as the last autosave. The console save is used here rather than the
	// connector's UDP call because the fleet pauses before it saves: a tick-paused
	// server cannot drain its UDP socket, so the UDP request can never be answered.
	mux.HandleFunc("POST /save", func(w http.ResponseWriter, r *http.Request) {
		value, err := node.submit("save", 3*time.Minute, func() (any, error) {
			out, err := node.rconCommand("/save " + node.instance)
			if err != nil {
				return nil, err
			}
			return map[string]string{"output": out, "saved": node.savePath()}, nil
		})
		if err != nil {
			errorJSON(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})

	mux.HandleFunc("POST /save/create", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if err := decode(r, &body); err != nil || body.Name == "" {
			errorJSON(w, http.StatusBadRequest, fmt.Errorf("a name is required"))
			return
		}

		if _, err := node.submit("create-save", 3*time.Minute, func() (any, error) {
			return nil, node.createSave(body.Name)
		}); err != nil {
			errorJSON(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"created": body.Name})
	})

	// Pausing is the fleet's, not the game's: it is how the manager holds five servers
	// still when the sixth stops answering, so nothing runs on without it.
	mux.HandleFunc("POST /pause", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Paused bool `json:"paused"`
		}
		if err := decode(r, &body); err != nil {
			errorJSON(w, http.StatusBadRequest, err)
			return
		}

		value, err := node.submit("pause", time.Minute, func() (any, error) {
			// RCON first. A save or a start can leave the world tick-paused, and while
			// it is paused the mod cannot poll its UDP socket at all. The bootstrap
			// command only toggles the pause, carries no data, and is the one RCON
			// exception; the UDP call remains the fallback for a game whose RCON is not
			// listening yet.
			action := "pause"
			if !body.Paused {
				action = "unpause"
			}
			// RCON is the only path that works while the game is paused. A server that
			// has just started may not be listening on RCON yet, so retry long enough to
			// cover the load window instead of falling back to UDP that cannot work.
			deadline := time.Now().Add(10 * time.Second)
			var out string
			var err error
			for {
				out, err = node.rconCommand("/server-connector-bootstrap " + action)
				if err == nil {
					return map[string]any{"output": out, "paused": body.Paused, "bootstrap": true}, nil
				}
				if time.Now().After(deadline) {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			out, fallbackErr := node.modCall("set_paused", body.Paused)
			if fallbackErr != nil {
				return nil, fmt.Errorf("bootstrap %s failed (%v); udp pause failed: %w", action, err, fallbackErr)
			}
			return map[string]any{"output": out, "paused": body.Paused}, nil
		})
		if err != nil {
			errorJSON(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})

	// What this server's platforms are, from the cache the housekeeping loop fills: the
	// manager polls this every few seconds and must not be made to wait on an RCON round
	// trip, which is what a live read here amounted to -- an empty body every poll.
	mux.HandleFunc("GET /platforms", func(w http.ResponseWriter, r *http.Request) {
		state := node.state.snapshot()

		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		if len(state.Platforms) == 0 {
			_, _ = w.Write([]byte(`{"instance":"` + node.instance + `","platforms":[]}`))
			return
		}
		_, _ = w.Write(state.Platforms)
	})

	// An order rather than a question: the manager pushes the fleet's platform list and this
	// server's copies are made to match it.
	mux.HandleFunc("POST /platforms/mirror", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Platforms []json.RawMessage `json:"platforms"`
		}
		if err := decode(r, &body); err != nil {
			errorJSON(w, http.StatusBadRequest, err)
			return
		}

		raw, err := node.modCall("mirror_platforms", body.Platforms)
		if err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}

		var envelope struct {
			Output string `json:"output"`
		}
		if err := decodeFirst(raw, &envelope); err == nil && envelope.Output != "" {
			raw = envelope.Output
		}

		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		_, _ = w.Write([]byte(raw))
	})

	mux.HandleFunc("GET /log/tail", func(w http.ResponseWriter, r *http.Request) {
		lines, err := node.logTail(envInt("LOG_TAIL_LINES", 500))
		if err != nil {
			errorJSON(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, lines)
	})

	mux.HandleFunc("GET /log/stream", node.streamLog)
}

func registerModInterface(mux *http.ServeMux, node *Node) {
	// What the mod has seen since it was last asked: joins and surface changes the
	// manager cannot observe for itself. The node is the only thing that can reach
	// into the game, so this is how an in-game event reaches the brain.
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, node.takeEvents())
	})

	// The tech tree as this server has it, from the loop's own refresh.
	mux.HandleFunc("GET /research", func(w http.ResponseWriter, r *http.Request) {
		state := node.state.snapshot()
		if state.Research == nil {
			writeJSON(w, http.StatusOK, Research{Instance: node.instance})
			return
		}
		writeJSON(w, http.StatusOK, state.Research)
	})

	// The shared research coming back. The manager owns the merge; a node applies
	// what it is told.
	mux.HandleFunc("POST /research", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Researched []string       `json:"researched"`
			Current    string         `json:"current"`
			Progress   float64        `json:"progress"`
			Levels     map[string]int `json:"levels"`
		}
		if err := decode(r, &body); err != nil {
			errorJSON(w, http.StatusBadRequest, err)
			return
		}

		value, err := node.submit("apply-research", 2*time.Minute, func() (any, error) {
			// Batched on purpose: one RCON frame is capped near 4 KB, so a full
			// technology list sent as a single command is a command that never
			// arrives.
			const batch = 20
			applied := 0

			for start := 0; start < len(body.Researched); start += batch {
				end := start + batch
				if end > len(body.Researched) {
					end = len(body.Researched)
				}

				if _, err := node.modCall("apply_research", map[string]any{
					"researched": body.Researched[start:end],
				}); err != nil {
					return nil, err
				}
				applied += end - start
			}

			// Levels are a map, so they are batched by their own count and sent as a
			// slice of it per call. The mod raises a level and never lowers one, so a
			// batch that is only partly behind is still a safe write.
			names := make([]string, 0, len(body.Levels))
			for name := range body.Levels {
				names = append(names, name)
			}
			sort.Strings(names)

			levels := 0
			for start := 0; start < len(names); start += batch {
				end := start + batch
				if end > len(names) {
					end = len(names)
				}

				slice := map[string]int{}
				for _, name := range names[start:end] {
					slice[name] = body.Levels[name]
				}

				if _, err := node.modCall("apply_research", map[string]any{"levels": slice}); err != nil {
					return nil, err
				}
				levels += len(slice)
			}

			// Where the research in progress stands, sent on its own so it cannot
			// push a batch over the cap.
			if body.Current != "" {
				if _, err := node.modCall("apply_research", map[string]any{
					"current":  body.Current,
					"progress": body.Progress,
				}); err != nil {
					return nil, err
				}
			}

			// The cache is about to be wrong, so the next pass refreshes it rather
			// than the manager reading back what it just wrote.
			node.expireCache()

			return map[string]any{"applied": applied, "levels": levels, "current": body.Current}, nil
		})
		if err != nil {
			errorJSON(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})

	// Where a player's body is, as the manager decided. Through the mod's own
	// command -- never `/c`, which marks the save as cheated and echoes into chat.
	mux.HandleFunc("POST /body", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Player string `json:"player"`
			Server string `json:"server"`
		}
		if err := decode(r, &body); err != nil || body.Player == "" {
			errorJSON(w, http.StatusBadRequest, fmt.Errorf("a player is required"))
			return
		}

		var location any
		if body.Server != "" {
			location = body.Server
		}

		value, err := node.submit("set-body", time.Minute, func() (any, error) {
			out, err := node.modCall("set_body_location", body.Player, location)
			return map[string]string{"output": out}, err
		})
		if err != nil {
			errorJSON(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})

	// The rest of the topology, for this server to hand to its mod. The manager owns
	// the content; the node only carries it into Lua.
	//
	// The entries are passed through whole rather than field by field: surfaces, primary and
	// editor are part of the topology now, and a node that rebuilt the map from three known
	// fields would silently drop them.
	mux.HandleFunc("POST /topology", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Servers map[string]map[string]any `json:"servers"`
		}
		if err := decode(r, &body); err != nil {
			errorJSON(w, http.StatusBadRequest, fmt.Errorf("servers is required"))
			return
		}

		servers := body.Servers

		value, err := node.submit("topology", time.Minute, func() (any, error) {
			out, err := node.modCall("set_topology", servers)
			return map[string]string{"output": out}, err
		})
		if err != nil {
			errorJSON(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})

	// The whole mod interface, for anything the endpoints above do not cover.
	mux.HandleFunc("POST /call", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Mod  string `json:"mod"`
			Fn   string `json:"fn"`
			Args []any  `json:"args"`
		}
		if err := decode(r, &body); err != nil || body.Fn == "" {
			errorJSON(w, http.StatusBadRequest, fmt.Errorf("fn is required"))
			return
		}
		if body.Mod == "" {
			body.Mod = modInterface
		}

		value, err := node.submit("call "+body.Fn, time.Minute, func() (any, error) {
			out, err := node.modCallOn(body.Mod, body.Fn, body.Args...)
			return map[string]string{"output": out}, err
		})
		if err != nil {
			errorJSON(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})

	// Raw RCON, for an internal diagnostic that needs a mod command rather than the mod's
	// UDP call table. The manager uses it for tests; normal game paths do not come here.
	mux.HandleFunc("POST /rcon", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Command string `json:"command"`
		}
		if err := decode(r, &body); err != nil || strings.TrimSpace(body.Command) == "" {
			errorJSON(w, http.StatusBadRequest, fmt.Errorf("command is required"))
			return
		}

		value, err := node.submit("rcon "+body.Command, time.Minute, func() (any, error) {
			out, err := node.rconCommand(body.Command)
			return map[string]string{"output": out}, err
		})
		if err != nil {
			errorJSON(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})

}

func registerFiles(mux *http.ServeMux, node *Node) {
	// The generic file surface, confined to the four roots in files.go. The manager
	// reads what these files mean; the node holds them.
	mux.HandleFunc("GET /files/{root}", node.handleList)
	mux.HandleFunc("GET /files/{root}/{path...}", node.handleRead)
	mux.HandleFunc("PUT /files/{root}/{path...}", node.handleWrite)
	mux.HandleFunc("DELETE /files/{root}/{path...}", node.handleRemove)
}

func registerSaves(mux *http.ServeMux, node *Node) {
	mux.HandleFunc("GET /saves", func(w http.ResponseWriter, r *http.Request) {
		entries, err := node.listRoot("saves", "")
		if err != nil {
			errorJSON(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, entries)
	})

	// The save, as a file. The manager bundles all of them into one artefact, so a
	// node has to be able to hand its save over and take one back.
	mux.HandleFunc("GET /saves/{save}", func(w http.ResponseWriter, r *http.Request) {
		file, info, err := node.readFile("saves", r.PathValue("save"))
		if err != nil {
			errorJSON(w, http.StatusNotFound, err)
			return
		}
		defer file.Close()

		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-File-ModTime", info.ModTime().UTC().Format(time.RFC3339))
		if _, err := io.Copy(w, file); err != nil {
			log.Printf("[%s] streaming the save failed: %v", node.instance, err)
		}
	})

	mux.HandleFunc("PUT /saves/{save}", func(w http.ResponseWriter, r *http.Request) {
		if err := node.writeFile("saves", r.PathValue("save"), r.Body); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"written": r.PathValue("save")})
	})

	// A restore is the world, not one more file: it supersedes the others so a newer
	// autosave left beside it cannot win on the next start.
	// PUT, because it is the save named in the path being put there. It was POST and the
	// manager sends PUT, so every restore was answered with a 405 and no save was ever put
	// back: the load looked like it worked because the fleet started, on the world it
	// already had.
	mux.HandleFunc("PUT /saves/{save}/restore", func(w http.ResponseWriter, r *http.Request) {
		if err := node.replaceSave(r.PathValue("save"), r.Body); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"restored": r.PathValue("save")})
	})

	mux.HandleFunc("DELETE /saves/{save}", func(w http.ResponseWriter, r *http.Request) {
		if err := node.removeFile("saves", r.PathValue("save")); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"removed": r.PathValue("save")})
	})

	// The save header lives inside the archive, and the manager decodes it. Sending
	// tens of megabytes so it can read a few kilobytes would be waste on every page
	// load, so the member comes out here.
	mux.HandleFunc("GET /saves/{save}/level", func(w http.ResponseWriter, r *http.Request) {
		member := "level.dat"
		if r.URL.Query().Get("member") == "level-init" {
			member = "level-init.dat"
		}

		file, err := node.levelData("saves", r.PathValue("save"), member)
		if err != nil {
			errorJSON(w, http.StatusNotFound, err)
			return
		}
		defer file.Close()

		w.Header().Set("Content-Type", "application/octet-stream")
		if _, err := io.Copy(w, file); err != nil {
			log.Printf("[%s] streaming %s failed: %v", node.instance, member, err)
		}
	})
}

func registerMods(mux *http.ServeMux, node *Node) {
	// Listing and downloading are open; everything that changes the set is the
	// manager's decision, and the manager enforces who may make it.
	mux.HandleFunc("GET /mods", func(w http.ResponseWriter, r *http.Request) {
		mods, err := node.listMods()
		if err != nil {
			errorJSON(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, mods)
	})

	mux.HandleFunc("GET /mods/archive", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="mods.zip"`)
		if err := node.archiveMods(w); err != nil {
			log.Printf("[%s] building the mod archive failed: %v", node.instance, err)
		}
	})

	// The fleet's set. It may restart the server to load it, which is why it is a
	// job rather than a file write.
	mux.HandleFunc("POST /mods", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Mods []Mod `json:"mods"`
		}
		if err := decode(r, &body); err != nil {
			errorJSON(w, http.StatusBadRequest, err)
			return
		}

		value, err := node.submit("set-mods", 10*time.Minute, func() (any, error) {
			return node.setMods(body.Mods)
		})
		if err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})

	mux.HandleFunc("POST /mods/toggle", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		}
		if err := decode(r, &body); err != nil || body.Name == "" {
			errorJSON(w, http.StatusBadRequest, fmt.Errorf("a mod name is required"))
			return
		}

		if err := node.toggleMod(body.Name, body.Enabled); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": body.Name, "enabled": body.Enabled})
	})

	mux.HandleFunc("DELETE /mods/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := node.deleteMod(r.PathValue("name")); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"removed": r.PathValue("name")})
	})
}

func registerSettings(mux *http.ServeMux, node *Node) {
	// config.ini, as text: the manager parses it, the node only holds it.
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) {
		file, _, err := node.readFile("config", "config.ini")
		if err != nil {
			errorJSON(w, http.StatusNotFound, err)
			return
		}
		defer file.Close()

		raw, err := io.ReadAll(file)
		if err != nil {
			errorJSON(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"contents": string(raw)})
	})

	// The values the game ships in its own example, so the settings page can mark a
	// field that still holds its default.
	mux.HandleFunc("GET /settings/defaults", func(w http.ResponseWriter, r *http.Request) {
		node.serveFile(w, "data", "server-settings.example.json")
	})

	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, r *http.Request) {
		node.serveFile(w, "config", "server-settings.json")
	})

	mux.HandleFunc("PUT /settings", func(w http.ResponseWriter, r *http.Request) {
		if err := node.writeFile("config", "server-settings.json", r.Body); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"written": "server-settings.json"})
	})

	// The settings the game itself keeps in mod-settings.dat, which it writes beside
	// the mods whose settings they are. Bytes both ways: the manager has the codec,
	// the node has the file.
	mux.HandleFunc("GET /game-settings", func(w http.ResponseWriter, r *http.Request) {
		node.serveFile(w, "mods", "mod-settings.dat")
	})

	mux.HandleFunc("PUT /game-settings", func(w http.ResponseWriter, r *http.Request) {
		if err := node.writeFile("mods", "mod-settings.dat", r.Body); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"written": "mods/mod-settings.dat"})
	})

	// The game reads its admin list from its own working directory, so this is a
	// named endpoint rather than a path under one of the file roots.
	mux.HandleFunc("GET /adminlist", func(w http.ResponseWriter, r *http.Request) {
		raw, err := os.ReadFile(filepath.Join(node.dir, "server-adminlist.json"))
		if err != nil {
			writeJSON(w, http.StatusOK, []string{})
			return
		}

		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		fmt.Fprint(w, string(raw))
	})

	mux.HandleFunc("PUT /adminlist", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			errorJSON(w, http.StatusBadRequest, err)
			return
		}

		var names []string
		if err := json.Unmarshal(raw, &names); err != nil {
			errorJSON(w, http.StatusBadRequest, fmt.Errorf("the admin list must be a JSON array of names"))
			return
		}

		// The game reads this file at startup and lowercases what it finds, so it is
		// written as given and not interpreted here.
		if err := os.WriteFile(filepath.Join(node.dir, "server-adminlist.json"), raw, 0o664); err != nil {
			errorJSON(w, http.StatusConflict, err)
			return
		}

		writeJSON(w, http.StatusOK, map[string]int{"admins": len(names)})
	})
}
