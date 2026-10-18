package main

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"
)

// A conversion can be stopped between its steps. The manager blocks on the call that runs
// this sequence, so it cannot stop it by itself -- the node has to be told, and it checks
// between surfaces rather than at the end of the world.
var convertCancel atomic.Bool

// Converting a save into this server's world.
//
// The node drives the whole sequence, one step at a time: stop whatever is running, start on
// the save, walk every surface except the one this server keeps calling the mod's primitive
// for each, save, stop. The sequence belongs here -- it is steps -- and the mod is only the
// way into the game's components, clearing one named surface per call.
//
// It must be run with nobody connected. Everything here is a world change, world changes are
// not replicated to clients, and a client that is joining still counts as a player.
func (n *Node) convert(save string, keep []string, version string) (any, error) {
	// A cancel is for one conversion. Left set, it would stop the next one before it began --
	// which is exactly what a test of mine did to nauvis.
	convertCancel.Store(false)

	if n.processRunning() {
		if err := n.stop(); err != nil {
			return nil, fmt.Errorf("could not stop the running server: %w", err)
		}
		if !n.waitForExit(3 * time.Minute) {
			return nil, fmt.Errorf("the server would not stop")
		}
	}

	// The version is given, not looked up: installedVersion() answers only while a game is
	// already running, so a conversion (which starts one) got an empty string and refused to
	// do anything at all. This is the same version the /start route starts with.
	if version == "" {
		version = n.installedVersion()
	}
	if version == "" {
		return nil, fmt.Errorf("no version to start the game with")
	}

	if err := n.start(version, save); err != nil {
		return nil, fmt.Errorf("could not start on %s: %w", save, err)
	}

	// The game is told what it is, here, by the conversion.
	//
	// Identification normally happens in the node's housekeeping loop, and a conversion holds
	// the node's command queue for as long as it runs -- so nothing else gets a turn, the mod
	// stays unconfigured, and every call it exposes refuses. That is what made a conversion
	// load a world perfectly and then cut nothing down.
	n.ensureIdentified()

	// A 170MB world takes as long as it takes, and nothing can be done to it until the game
	// has it.
	if !n.waitIdentified(45 * time.Minute) {
		return nil, fmt.Errorf("the server never came up on %s", save)
	}

	if convertCancel.Load() {
		_ = n.kill()
		return nil, fmt.Errorf("cancelled")
	}

	// The cutting belongs to the private converter mod, not to this node. It decides per
	// surface -- delete and re-create the ones this build can delete, strip the one it
	// cannot, a batch per tick -- and it counts what it has to do, so its progress is a real
	// percentage. The node says what to keep and watches it run.
	if _, err := n.converterCall("start", keep); err != nil {
		_ = n.kill()
		return nil, fmt.Errorf("the converter refused the job: %w", err)
	}

	status := map[string]any{}
	deadline := time.Now().Add(4 * time.Hour)
	for {
		answer, err := n.converterCall("status")
		if err != nil {
			log.Printf("[%s] could not read the converter's status: %v", n.instance, err)
		} else {
			status = answer
			log.Printf("[%s] converting: %v", n.instance, answer)
			if done, _ := answer["done"].(bool); done {
				break
			}
		}

		if convertCancel.Load() {
			// Stopped without saving: half a world is not a world anybody should keep.
			_ = n.kill()
			return nil, fmt.Errorf("cancelled")
		}
		if time.Now().After(deadline) {
			_ = n.kill()
			return nil, fmt.Errorf("the conversion did not finish in four hours")
		}
		time.Sleep(5 * time.Second)
	}

	// What the stripped world costs, measured with the game idle and before it is stopped:
	// these are the numbers the manager shows per planet.
	measured := n.measureLoad()

	if convertCancel.Load() {
		_ = n.kill()
		return nil, fmt.Errorf("cancelled before saving")
	}

	if _, err := n.rconCommand("/save"); err != nil {
		return nil, fmt.Errorf("could not save the stripped world: %w", err)
	}

	if err := n.stop(); err != nil {
		return nil, fmt.Errorf("could not stop afterwards: %w", err)
	}
	if !n.waitForExit(5 * time.Minute) {
		return nil, fmt.Errorf("the server would not stop after saving")
	}

	return map[string]any{
		"instance": n.instance,
		"save":     save,
		"keep":     keep,
		"entities": status["entities"],
		"total":    status["total"],
		"chunks":   status["chunks"],
		"percent":  status["percent"],
		"rss_mib":  measured["rss_mib"],
		"peak_mib": measured["peak_mib"],
		"ups":      measured["ups"],
	}, nil
}

// measureLoad reads what the loaded, stripped world is actually costing: its RSS and peak
// from /proc, and UPS from two tick samples three seconds apart. Measured here rather than
// from housekeeping because the conversion holds the loop, so the last housekeeping sample
// is stale by however long the strip took.
func (n *Node) measureLoad() map[string]any {
	first, err := n.readTelemetry()
	if err != nil {
		return map[string]any{}
	}

	time.Sleep(3 * time.Second)

	second, err := n.readTelemetry()
	if err != nil {
		return map[string]any{}
	}

	rss, peak := n.gameMemory()

	ups := 0.0
	if second.Tick > first.Tick {
		ups = float64(second.Tick-first.Tick) / 3.0
	}

	return map[string]any{"rss_mib": rss, "peak_mib": peak, "ups": ups}
}

const converterInterface = "server-connector-converter"

// converterCall invokes the private converter's interface. It is a mod of its own with its
// own command, so it cannot share modCall: one command name per mod. The converter answers
// with plain JSON rather than the public mod's envelope.
func (n *Node) converterCall(fn string, args ...any) (map[string]any, error) {
	payload, err := json.Marshal(map[string]any{"fn": fn, "args": args})
	if err != nil {
		return nil, err
	}

	out, err := n.rconCommand(fmt.Sprintf("/%s-call %s", converterInterface, payload))
	if err != nil {
		return nil, err
	}

	var answer map[string]any
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		return nil, fmt.Errorf("the converter answered %q, which is not readable: %w", out, err)
	}

	if ok, present := answer["ok"]; present {
		if okBool, isBool := ok.(bool); isBool && !okBool {
			return answer, fmt.Errorf("the converter refused %s: %v", fn, answer["error"])
		}
	}
	return answer, nil
}

// modSurfaces asks the mod what surfaces this world has. It answers with one comma-joined
// string, because an empty Lua table leaves JSON as an object rather than an array.
func (n *Node) modSurfaces() ([]string, error) {
	raw, err := n.modCall("surfaces")
	if err != nil {
		return nil, err
	}

	var answer struct {
		Surfaces string `json:"surfaces"`
		Output   string `json:"output"`
	}
	if err := json.Unmarshal([]byte(raw), &answer); err != nil {
		return nil, fmt.Errorf("the mod answered %q, which is not readable: %w", raw, err)
	}

	// Tolerantly: some routes wrap the mod's reply in the node's own envelope, and which one
	// this is should not be something to remember.
	list := answer.Surfaces
	if list == "" && answer.Output != "" {
		var inner struct {
			Surfaces string `json:"surfaces"`
		}
		if err := json.Unmarshal([]byte(answer.Output), &inner); err == nil {
			list = inner.Surfaces
		}
	}

	if list == "" {
		return nil, fmt.Errorf("the mod named no surfaces: %q", raw)
	}

	return strings.Split(list, ","), nil
}

// waitIdentified waits until the game is up and its mod has answered.
func (n *Node) waitIdentified(limit time.Duration) bool {
	deadline := time.Now().Add(limit)

	for time.Now().Before(deadline) {
		health := n.health()
		if health.Running && health.Identified {
			return true
		}
		time.Sleep(3 * time.Second)
	}

	return false
}

// platformSurfaces is the surfaces that belong to a platform, which a space server keeps.
func (n *Node) platformSurfaces() []string {
	raw, err := n.modCall("surfaces")
	if err != nil {
		return nil
	}

	var answer struct {
		Platforms string `json:"platforms"`
		Output    string `json:"output"`
	}
	if err := json.Unmarshal([]byte(raw), &answer); err != nil {
		return nil
	}

	list := answer.Platforms
	if list == "" && answer.Output != "" {
		var inner struct {
			Platforms string `json:"platforms"`
		}
		if err := json.Unmarshal([]byte(answer.Output), &inner); err == nil {
			list = inner.Platforms
		}
	}

	if list == "" {
		return nil
	}

	return strings.Split(list, ",")
}
