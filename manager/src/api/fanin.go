package api

import (
	"bufio"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/api/websocket"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// One websocket for the whole fleet.
//
// The interface already holds one connection and subscribes to two rooms, so the
// manager holds one stream per node and re-broadcasts into those same rooms. Each
// message carries the server it came from, because a console page is looking at one
// server's output and a fleet board at all of them.

type fleetLog struct {
	Node string `json:"node"`
	Line string `json:"line"`
}

func StartFanIn() {
	for _, node := range registry.List() {
		go followNodeLogs(node)
	}

	go broadcastBoard()
}

// followNodeLogs keeps a stream open on one node's game log, reconnecting for as
// long as the manager runs.
//
// A node that is down simply has nothing to say; the reconnect is what makes the
// console page work again after a node restarts, without anybody reloading.
func followNodeLogs(node nodes.Node) {
	for {
		response, err := registry.Follow(node, "/log/stream")
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}

		scanner := bufio.NewScanner(response.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}

			encoded, err := json.Marshal(fleetLog{Node: node.ID, Line: strings.TrimPrefix(line, "data: ")})
			if err != nil {
				continue
			}

			websocket.WebsocketHub.GetRoom("gamelog").Send(string(encoded))
		}

		response.Body.Close()
		log.Printf("fan-in: %s log stream ended, reconnecting", node.ID)
		time.Sleep(2 * time.Second)
	}
}

// broadcastBoard keeps the sidebar current.
//
// It sends the whole board rather than one server's status, because the switcher
// makes every server's state relevant to every page: choosing a server should not
// need a reload to learn whether it is up.
func broadcastBoard() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		boardMu.RLock()
		out := make([]ServerState, 0, len(registry.List()))
		for _, node := range registry.List() {
			state, ok := board[node.ID]
			if !ok {
				state = ServerState{Node: node, Error: "not polled yet"}
			}
			out = append(out, state)
		}
		boardMu.RUnlock()

		encoded, err := json.Marshal(out)
		if err != nil {
			continue
		}

		websocket.WebsocketHub.GetRoom("server_status").Send(string(encoded))
	}
}
