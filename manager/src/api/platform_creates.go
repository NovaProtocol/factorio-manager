package api

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// Carrying a player's platform request to the space server.
//
// A planet server cannot own a real platform. When the game creates one there, the mod
// destroys it and pushes "platform_create" with the name, planet, starter pack, quality and
// a request id. This file delivers that request: ask the space server's mod to build the
// platform, then ack the origin so the mod stops resending. The mod re-sends every ten
// seconds for an hour, so a manager restart rebuilds the queue on its own.

const (
	platformCreateRetry   = 10 * time.Second
	platformCreateForgive = time.Hour
)

type platformCreate struct {
	Instance    string
	Name        string
	Location    string
	StarterPack string
	Quality     string
	RequestID   string
}

type platformCreateReply struct {
	OK        bool   `json:"ok"`
	Error     string `json:"error"`
	Retry     bool   `json:"retry"`
	Permanent bool   `json:"permanent"`
	Name      string `json:"name"`
}

var (
	platformCreateMu   sync.Mutex
	platformCreates    = map[string]*platformCreate{}
	platformCreateDone = map[string]time.Time{}
	platformCreateName = map[string]bool{}
)

func platformCreateKey(p platformCreate) string {
	if p.RequestID != "" {
		return p.RequestID
	}
	return p.Instance + ":" + p.Name
}

// queuePlatformCreate starts one delivery, unless that request is already in flight, was
// finished recently, or another create holds the same name.
func queuePlatformCreate(p platformCreate) {
	key := platformCreateKey(p)
	platformCreateMu.Lock()
	if _, busy := platformCreates[key]; busy {
		platformCreateMu.Unlock()
		return
	}
	if when, done := platformCreateDone[key]; done && time.Since(when) < platformCreateForgive {
		platformCreateMu.Unlock()
		return
	}
	if platformCreateName[p.Name] {
		platformCreateMu.Unlock()
		return
	}
	platformCreates[key] = &p
	platformCreateName[p.Name] = true
	platformCreateMu.Unlock()

	safego.Go("a platform create", func() {
		deliverPlatformCreate(key, p)
	})
}

func finishPlatformCreate(key, name string) {
	platformCreateMu.Lock()
	delete(platformCreates, key)
	delete(platformCreateName, name)
	platformCreateDone[key] = time.Now()
	for doneKey, when := range platformCreateDone {
		if time.Since(when) > platformCreateForgive {
			delete(platformCreateDone, doneKey)
		}
	}
	platformCreateMu.Unlock()
}

// deliverPlatformCreate retries until the space server builds it or answers permanently.
// The mod's own resend keeps the request alive across a manager restart; this loop covers a
// space server that is still booting.
func deliverPlatformCreate(key string, p platformCreate) {
	for {
		reason, permanent := attemptPlatformCreate(p)
		if reason == "" {
			finishPlatformCreate(key, p.Name)
			return
		}
		if permanent {
			log.Printf("platform create: %s (%s) was refused: %s", p.Name, p.Location, reason)
			ackPlatformCreate(p, "", true, reason)
			finishPlatformCreate(key, p.Name)
			return
		}
		log.Printf("platform create: %s (%s) retrying in %s: %s",
			p.Name, p.Location, platformCreateRetry, reason)
		time.Sleep(platformCreateRetry)
	}
}

// attemptPlatformCreate returns ("", false) on success, (reason, permanent) otherwise.
func attemptPlatformCreate(p platformCreate) (string, bool) {
	space, known := spaceInstance()
	if !known {
		return "no space server in the fleet", false
	}
	if !isRunning(space.ID) {
		return "the space server is not running", false
	}

	args := map[string]any{
		"name":     p.Name,
		"location": p.Location,
		"origin":   p.Instance,
	}
	if p.StarterPack != "" {
		args["starter_pack"] = p.StarterPack
	}
	if p.Quality != "" {
		args["quality"] = p.Quality
	}
	if p.RequestID != "" {
		args["request_id"] = p.RequestID
	}

	raw, err := callMod(space, "platform_create", args)
	if err != nil {
		return err.Error(), false
	}
	var reply platformCreateReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "unreadable answer from the space server: " + err.Error(), false
	}
	if reply.OK {
		ackPlatformCreate(p, reply.Name, false, "")
		log.Printf("platform create: %s (%s) built on the space server as %s",
			p.Name, p.Location, reply.Name)
		return "", false
	}
	if reply.Permanent {
		return reply.Error, true
	}
	return reply.Error, false
}

// ackPlatformCreate tells the origin server that its request has been answered, so the mod
// deletes the record and stops resending.
func ackPlatformCreate(p platformCreate, finalName string, failed bool, reason string) {
	origin, known := registry.Get(p.Instance)
	if !known {
		return
	}
	args := map[string]any{"name": p.Name}
	if p.RequestID != "" {
		args["request_id"] = p.RequestID
	}
	if finalName != "" {
		args["final_name"] = finalName
	}
	if failed {
		args["failed"] = true
		if reason != "" {
			args["error"] = reason
		}
	}
	if _, err := callMod(origin, "platform_create_ack", args); err != nil {
		log.Printf("platform create: could not ack %s on %s: %v", p.Name, p.Instance, err)
	}
}
