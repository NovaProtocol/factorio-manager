package api

import (
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// Moving a pending platform request to the server that owns its planet.
//
// The mod on a planet server finds a request whose planet is another server's. It destroys
// the request there and pushes "platform_request_moved". This file delivers that move:
// resolve the planet to a node, ask the node's mod to recreate the request, and ack the
// origin so the mod stops resending. UDP can drop and the mod re-sends every ten seconds, so
// duplicates are expected and deduplicated by id.
//
// The mod's create call is idempotent by name: a retry after a lost ack returns
// existed=true, which is treated as success.

const (
	requestMoveTimeout = 5 * time.Minute
	requestMoveRetry   = 5 * time.Second
	requestMoveForgive = 10 * time.Minute
)

type requestMove struct {
	ID          string
	Name        string
	Planet      string
	StarterPack string
	Quality     string
	Origin      string
}

type requestPlatformReply struct {
	OK        bool   `json:"ok"`
	Existed   bool   `json:"existed"`
	Error     string `json:"error"`
	Name      string `json:"name"`
	Requested string `json:"requested"`
	Renamed   bool   `json:"renamed"`
}

var (
	requestMoveMu   sync.Mutex
	requestMoves    = map[string]*requestMove{} // in flight, by id
	requestMoveDone = map[string]time.Time{}    // finished, for duplicate UDP
)

// queueRequestMove starts one delivery, unless that id is already in flight or was finished
// recently. The mod resends every ten seconds until acked, so most calls here are no-ops.
func queueRequestMove(move requestMove) {
	requestMoveMu.Lock()
	if _, busy := requestMoves[move.ID]; busy {
		requestMoveMu.Unlock()
		return
	}
	if when, done := requestMoveDone[move.ID]; done && time.Since(when) < requestMoveForgive {
		requestMoveMu.Unlock()
		return
	}
	requestMoves[move.ID] = &move
	requestMoveMu.Unlock()

	safego.Go("a request move", func() {
		deliverRequestMove(move)
	})
}

func finishRequestMove(id string) {
	requestMoveMu.Lock()
	delete(requestMoves, id)
	requestMoveDone[id] = time.Now()
	for doneID, when := range requestMoveDone {
		if time.Since(when) > requestMoveForgive {
			delete(requestMoveDone, doneID)
		}
	}
	requestMoveMu.Unlock()
}

// deliverRequestMove retries for up to requestMoveTimeout. A permanent answer from the mod
// (name taken, wrong server) stops it at once and is logged loudly; anything else is retried.
func deliverRequestMove(move requestMove) {
	deadline := time.Now().Add(requestMoveTimeout)

	for {
		reason, permanent := attemptRequestMove(move)
		if reason == "" {
			log.Printf("request move: %s (%s) recreated on %s", move.Name, move.Planet, move.Planet)
			finishRequestMove(move.ID)
			return
		}
		if permanent {
			log.Printf("request move: %s (%s) was NOT moved: %s", move.Name, move.Planet, reason)
			ackRequestMoveFailed(move, reason)
			finishRequestMove(move.ID)
			return
		}
		if time.Now().After(deadline) {
			log.Printf("request move: %s (%s) was NOT moved after %s: %s",
				move.Name, move.Planet, requestMoveTimeout, reason)
			ackRequestMoveFailed(move, reason)
			finishRequestMove(move.ID)
			return
		}
		log.Printf("request move: %s (%s) retrying in %s: %s", move.Name, move.Planet, requestMoveRetry, reason)
		time.Sleep(requestMoveRetry)
	}
}

// attemptRequestMove returns ("", false) on success, (reason, permanent) otherwise.
func attemptRequestMove(move requestMove) (string, bool) {
	target, known := registry.Get(move.Planet)
	if !known {
		return "no server owns the planet " + move.Planet, false
	}
	if !isRunning(target.ID) {
		return "the " + move.Planet + " server is not running", false
	}

	args := map[string]any{
		"planet": move.Planet,
		"name":   move.Name,
	}
	if move.StarterPack != "" {
		args["starter_pack"] = move.StarterPack
	}
	if move.Quality != "" {
		args["quality"] = move.Quality
	}

	var envelope struct {
		Output string `json:"output"`
	}
	err := registry.Post(target, "/call", map[string]any{
		"fn":   "request_platform",
		"args": []any{args},
	}, &envelope, nodes.WriteTimeout)
	if err != nil {
		return err.Error(), false
	}

	reply := decodeRequestReply(envelope.Output)
	if reply.OK {
		if reply.Renamed {
			log.Printf("request move: %s (%s) was recreated as %s", move.Name, move.Planet, reply.Name)
		}
		ackRequestMove(move)
		return "", false
	}
	if reply.Error == "name_taken" || reply.Error == "wrong server" {
		return reply.Error, true
	}
	if reply.Error == "" {
		return "no answer from " + move.Planet, false
	}
	return reply.Error, false
}

// decodeRequestReply tolerates an RCON answer that carries more than one JSON value, which is
// how the node returns what the mod printed.
func decodeRequestReply(output string) requestPlatformReply {
	var reply requestPlatformReply
	decoder := json.NewDecoder(strings.NewReader(strings.TrimSpace(output)))
	if err := decoder.Decode(&reply); err != nil {
		return requestPlatformReply{}
	}
	return reply
}

// ackRequestMoveFailed tells the origin the move will not happen, so the mod stops
// resending and the player is told to make the request again.
func ackRequestMoveFailed(move requestMove, reason string) {
	origin, known := registry.Get(move.Origin)
	if !known {
		return
	}
	var envelope struct {
		Output string `json:"output"`
	}
	err := registry.Post(origin, "/call", map[string]any{
		"fn": "request_moved_ack",
		"args": []any{map[string]any{
			"id":     move.ID,
			"failed": true,
			"error":  reason,
		}},
	}, &envelope, nodes.WriteTimeout)
	if err != nil {
		log.Printf("request move: could not send the failure for %s to %s: %v", move.Name, move.Origin, err)
	}
}

func ackRequestMove(move requestMove) {
	origin, known := registry.Get(move.Origin)
	if !known {
		log.Printf("request move: no origin server %s to acknowledge %s", move.Origin, move.Name)
		return
	}
	var envelope struct {
		Output string `json:"output"`
	}
	err := registry.Post(origin, "/call", map[string]any{
		"fn":   "request_moved_ack",
		"args": []any{map[string]any{"id": move.ID}},
	}, &envelope, nodes.WriteTimeout)
	if err != nil {
		// Not fatal: the move itself landed. The mod will resend until the ack gets through.
		log.Printf("request move: could not acknowledge %s to %s yet: %v", move.Name, move.Origin, err)
	}
}
