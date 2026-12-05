package api

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// The world's speed, one server at a time.
//
// Factorio keeps its simulation speed in the running game and writes it to nothing, so a server
// that restarts comes back at 1x. The manager therefore keeps it: the speed is stored per server,
// set on the game when one is running, and put back on every start. That is also what lets it be
// set while a server is down, and what makes it survive the restarts a mod change or a load
// causes.
const (
	// A sanity range rather than a rule of the game.
	minGameSpeed = 0.1
	maxGameSpeed = 100.0

	speedsFile = "speeds.json"
)

func loadStoredSpeeds() map[string]float64 {
	raw, err := os.ReadFile(profileMetaPath(speedsFile))
	if err != nil {
		return map[string]float64{}
	}

	out := map[string]float64{}
	if err := json.Unmarshal(raw, &out); err != nil {
		log.Printf("speeds: unreadable, ignoring: %v", err)
		return map[string]float64{}
	}
	return out
}

func saveStoredSpeeds(speeds map[string]float64) error {
	encoded, err := json.MarshalIndent(speeds, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(activeProfile().MetaDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(profileMetaPath(speedsFile), encoded, 0o644)
}

func storedSpeedOf(id string) (float64, bool) {
	speed, ok := loadStoredSpeeds()[id]
	return speed, ok
}

func setStoredSpeed(id string, speed float64) error {
	speeds := loadStoredSpeeds()
	speeds[id] = speed
	return saveStoredSpeeds(speeds)
}

// clearStoredSpeed forgets a speed. An instance that has become external is not the manager's
// game any more, and a stored number left behind would be put back if it were ever hosted again.
func clearStoredSpeed(id string) {
	speeds := loadStoredSpeeds()
	if _, stored := speeds[id]; !stored {
		return
	}
	delete(speeds, id)
	if err := saveStoredSpeeds(speeds); err != nil {
		log.Printf("speed: could not forget %s: %v", id, err)
	}
}

// adoptStoredSpeeds takes an archive's speeds as the fleet's own, which is how a world keeps the
// speed it was saved at when it is loaded again.
func adoptStoredSpeeds(speeds map[string]float64) error {
	if len(speeds) == 0 {
		return nil
	}

	current := loadStoredSpeeds()
	for id, speed := range speeds {
		current[id] = speed
	}
	return saveStoredSpeeds(current)
}

// speedsFor is the fleet's stored speeds for the servers an archive holds, for its metadata: the
// numbers as they stand when the archive is written.
func speedsFor(planets map[string]map[string]any) map[string]float64 {
	out := map[string]float64{}
	stored := loadStoredSpeeds()
	for id := range planets {
		if speed, ok := stored[id]; ok {
			out[id] = speed
		}
	}
	return out
}

// validateSpeed is the range the manager will ask a server for.
func validateSpeed(speed float64) error {
	if math.IsNaN(speed) || math.IsInf(speed, 0) {
		return fmt.Errorf("%v is not a speed", speed)
	}
	if speed < minGameSpeed || speed > maxGameSpeed {
		return fmt.Errorf("a speed has to be between %g and %g", minGameSpeed, maxGameSpeed)
	}
	return nil
}

// FleetSpeedHandler stores a speed for each named server and sets it on the game where there is
// one running.
//
// Named rather than fleet-wide: several planets at once is the reason the world is spread over
// six servers, and each of them pays for its own speed.
func FleetSpeedHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Speeds map[string]float64 `json:"speeds"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}
	if len(body.Speeds) == 0 {
		fail(w, http.StatusBadRequest, "no speeds were given")
		return
	}

	out := map[string]string{}
	for id, speed := range body.Speeds {
		node, known := registry.Get(id)
		if !known {
			out[id] = "there is no such server"
			continue
		}
		if node.External {
			out[id] = "an external instance keeps its own speed"
			continue
		}

		if err := validateSpeed(speed); err != nil {
			out[id] = err.Error()
			continue
		}

		if err := setStoredSpeed(id, speed); err != nil {
			out[id] = err.Error()
			continue
		}

		if !isRunning(id) {
			out[id] = fmt.Sprintf("stored: %gx when it starts", speed)
			log.Printf("speed: %s stored as %gx", id, speed)
			continue
		}

		if err := applySpeed(id, speed); err != nil {
			out[id] = err.Error()
			continue
		}

		out[id] = fmt.Sprintf("running at %gx", speed)
		log.Printf("speed: %s runs at %gx", id, speed)
	}

	WriteResponse(w, out)
}

// applySpeed sets one speed on one running game, through the mod's own command.
//
// Not with a console line, which is what this started as: on a Factorio server a line that
// is not a registered command is *chat*. "game.speed = 2" reaches nobody, changes nothing,
// and returns no error, so it reads exactly like it worked -- it took a running world
// sitting at 1x to show it. The mod's command is the only way into Lua the manager has that
// does not mark the save as cheated.
func applySpeed(id string, speed float64) error {
	node, known := registry.Get(id)
	if !known {
		return fmt.Errorf("there is no such server")
	}

	var answer struct {
		Output string `json:"output"`
	}
	if err := registry.Post(node, "/call", map[string]any{"fn": "set_speed", "args": []any{speed}}, &answer, nodes.WriteTimeout); err != nil {
		return err
	}

	var said struct {
		OK    bool    `json:"ok"`
		Speed float64 `json:"speed"`
		Error string  `json:"error"`
	}
	if err := json.Unmarshal([]byte(answer.Output), &said); err != nil {
		return fmt.Errorf("the mod's answer was unreadable: %v", err)
	}
	if !said.OK {
		if said.Error != "" {
			return fmt.Errorf("%s", said.Error)
		}
		return fmt.Errorf("the mod would not set it")
	}

	return nil
}

// applyStoredSpeed sets a server's stored speed on it, off the poll: a game that has just come
// up is slow to answer RCON, and the poll must not wait for it.
func applyStoredSpeed(id string, speed float64) {
	if err := applySpeed(id, speed); err != nil {
		log.Printf("speed: %s is not at %gx: %v", id, speed, err)
		return
	}
	log.Printf("speed: %s put back to %gx", id, speed)
}

// sameSpeed compares two speeds as the game reports them.
func sameSpeed(a, b float64) bool {
	return math.Abs(a-b) < 0.001
}

// enforceStoredSpeed puts a server's stored speed back on the game after it has started.
//
// Called after every start, because the speed is not in anything the game reads: it boots at 1x
// and this is what makes it a 5x server again. RCON is not accepting commands the moment a start
// returns, so it is tried a few times rather than once.
func enforceStoredSpeed(id string) {
	speed, stored := storedSpeedOf(id)
	if !stored || speed == 1 {
		return
	}

	for attempt := 1; attempt <= 6; attempt++ {
		if !isRunning(id) {
			time.Sleep(2 * time.Second)
			continue
		}

		if err := applySpeed(id, speed); err != nil {
			log.Printf("speed: %s has not taken %gx yet: %v", id, speed, err)
			time.Sleep(2 * time.Second)
			continue
		}

		log.Printf("speed: %s back at %gx", id, speed)
		return
	}

	log.Printf("speed: %s never took %gx", id, speed)
}

// enforceStoredSpeeds is the same for every server, each on its own.
func enforceStoredSpeeds() {
	for _, node := range registry.Hosted() {
		node := node
		safego.Go("a stored speed", func() { enforceStoredSpeed(node.ID) })
	}
}
