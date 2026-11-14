package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/api"
	"github.com/OpenFactorioServerManager/factorio-server-manager/bootstrap"
	"github.com/OpenFactorioServerManager/factorio-server-manager/node"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

func main() {
	// get the all configs based on the flags
	config := bootstrap.NewConfig(os.Args[1:])

	// The interface reads the manager's log beside every server's.
	api.InstallManagerLog()

	// The node master is part of this process now. It owns the Factorio instances and
	// their APIs; the manager is the only client. Starting it before the registry means the
	// master and every instance are bound before the first poll.
	if err := node.Start(); err != nil {
		log.Fatalf("node: %v", err)
	}

	// The servers this manager runs. Nothing below knows how to start a game: it
	// asks the node that owns one, over HTTP.
	// The fleet is data: SERVERS_JSON seeds it once, servers.json is the source afterwards.
	api.SetRegistry(nodes.NewRegistry(api.InstancesFromSeed(config.Nodes)))

	// The active profile and its defaults have to exist before any page or server asks for
	// a save, a mod set or a settings file.
	if err := api.EnsureProfile(); err != nil {
		log.Fatalf("profile: %v", err)
	}

	// Initialize authentication system
	api.SetupAuth()

	// The fleet's copy of the settings, from disk: with the world down there is no server to read
	// them from, and the settings pages still have to show them.
	api.LoadCanonical()

	// Initialize HTTP router -- also initializes websocket
	router := api.NewRouter()

	// Poll the fleet, and stream every node's log into the interface's own rooms.
	api.StartPoller()
	api.StartFanIn()
	api.StartConnectorLayoutAudit()
	api.StartConnectorSyncAudit()

	// Server-side events from the mod (a platform docking) arrive as localhost UDP: the
	// mod cannot call the API itself, and the game has no socket without --enable-lua-udp.
	api.StartLuaUDP()

	// And save the world on the manager's own timer: the game's autosave cannot know about the
	// other five servers.
	api.StartSaveSchedule()

	server := &http.Server{
		Addr:    config.ServerIP + ":" + config.ServerPort,
		Handler: router,
		// A client that never finishes its headers is dropped instead of holding the
		// connection. No write timeout: the websocket and the log streams are long-lived.
		ReadHeaderTimeout: 10 * time.Second,
	}

	log.Printf("Starting server on: %s:%s", config.ServerIP, config.ServerPort)
	log.Fatal(server.ListenAndServe())
}
