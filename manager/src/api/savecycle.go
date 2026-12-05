package api

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// Saving the world, which is the manager's job and not the game's.
//
// A dedicated server autosaves on its own timer, and six servers doing that are six different
// moments of one world: two planets can be a minute apart, which is how a dupe, a lost stack or a
// research that went backwards happens. The manager therefore owns saving. It pauses everything,
// asks every server to write its save, waits for the writes to land, collects the six into one
// archive, reads that archive back to be sure it is whole, and unpauses. The game's own autosave is
// switched off to match -- see withoutUnsafeSettings -- so there is exactly one thing writing saves.
//
// The schedule is the manager's for the same reason the save is: only the manager knows about the
// other five servers.

const saveScheduleFile = "save-schedule.json"

// saveSchedule is what the fleet knows about saving: how often, and when it last did. SessionStartedAt
// is when this world was last started or loaded, which is what the interface's clock counts from --
// a world that was just opened has not been unsaved for a day.
type saveSchedule struct {
	IntervalMinutes  int       `json:"interval_minutes"`
	Retention        int       `json:"retention"`
	LastSavedAt      time.Time `json:"last_saved_at"`
	LastArchive      string    `json:"last_archive,omitempty"`
	SessionStartedAt time.Time `json:"session_started_at,omitempty"`
}

// One save at a time. A manual save landing on top of the scheduled one would have two archives
// being written from the same moment and one world paused twice.
var (
	saveMu      sync.Mutex
	saveRunning bool
)

func loadSaveSchedule() saveSchedule {
	if !hasActiveProfile() {
		return saveSchedule{}
	}
	raw, err := os.ReadFile(profileMetaPath(saveScheduleFile))
	if err != nil {
		return saveSchedule{}
	}

	var schedule saveSchedule
	if err := json.Unmarshal(raw, &schedule); err != nil {
		log.Printf("save schedule: unreadable, ignoring: %v", err)
		return saveSchedule{}
	}
	return schedule
}

func storeSaveSchedule(schedule saveSchedule) error {
	encoded, err := json.MarshalIndent(schedule, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(activeProfile().MetaDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(profileMetaPath(saveScheduleFile), encoded, 0o644)
}

// FleetSaveStatusHandler answers when the world was last saved, how often it is saved, and whether
// a save is running right now. The interface's clock is this: it counts the seconds it is given.
func FleetSaveStatusHandler(w http.ResponseWriter, r *http.Request) {
	schedule := loadSaveSchedule()

	saveMu.Lock()
	running := saveRunning
	saveMu.Unlock()

	started := false
	for _, node := range registry.Hosted() {
		if isRunning(node.ID) {
			started = true
			break
		}
	}

	WriteResponse(w, map[string]any{
		"interval_minutes":   schedule.IntervalMinutes,
		"retention":          effectiveRetention(schedule.Retention),
		"last_saved_at":      schedule.LastSavedAt,
		"last_archive":       schedule.LastArchive,
		"session_started_at": schedule.SessionStartedAt,
		"seconds_since_save": secondsSinceSave(schedule, started),
		"running":            running,
	})
}

// noteSessionStart is the world being opened: a start or a load puts the state that is on disk in
// play, so as far as the interface is concerned the world has just been saved. Without this the
// clock counted wall-clock time across a night with nothing running.
func noteSessionStart() {
	schedule := loadSaveSchedule()
	schedule.SessionStartedAt = time.Now()
	if err := storeSaveSchedule(schedule); err != nil {
		log.Printf("save schedule: could not note the start of the session: %v", err)
	}
}

// secondsSinceSave is how long the world has been unsaved *this session*: nothing at all while it
// is not running, and otherwise from whichever came last, the start of the session or the last save.
func secondsSinceSave(schedule saveSchedule, started bool) int {
	if !started {
		return 0
	}

	from := schedule.LastSavedAt
	if schedule.SessionStartedAt.After(from) {
		from = schedule.SessionStartedAt
	}
	if from.IsZero() {
		return 0
	}

	if seconds := int(time.Since(from).Seconds()); seconds > 0 {
		return seconds
	}
	return 0
}

// FleetSaveScheduleHandler sets how often the manager saves the world on its own. Zero is off, and
// off is a legitimate choice: the buttons on Controls save the world when somebody presses them.
func FleetSaveScheduleHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IntervalMinutes int  `json:"interval_minutes"`
		Retention       *int `json:"retention"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}
	if body.IntervalMinutes < 0 {
		fail(w, http.StatusBadRequest, "an interval cannot be negative")
		return
	}
	if body.Retention != nil && *body.Retention < 1 {
		fail(w, http.StatusBadRequest, "retention must keep at least one autosave")
		return
	}

	schedule := loadSaveSchedule()
	schedule.IntervalMinutes = body.IntervalMinutes
	if body.Retention != nil {
		schedule.Retention = *body.Retention
	}

	// Switching it on counts from now rather than from whenever the last save happened, so
	// turning the schedule on does not immediately fire a save on a fleet that was just saved
	// by hand.
	if schedule.IntervalMinutes > 0 && schedule.LastSavedAt.IsZero() {
		schedule.LastSavedAt = time.Now()
	}

	if err := storeSaveSchedule(schedule); err != nil {
		fail(w, http.StatusInternalServerError, "%s", err)
		return
	}

	log.Printf("save schedule: every %d minutes (0 is off)", schedule.IntervalMinutes)
	WriteResponse(w, map[string]any{
		"interval_minutes": schedule.IntervalMinutes,
		"retention":        effectiveRetention(schedule.Retention),
	})
}

// FleetSaveNowHandler saves the world and keeps it running: the manual save.
func FleetSaveNowHandler(w http.ResponseWriter, r *http.Request) {
	schedule, err := saveWorld("manual")
	if err != nil {
		fail(w, http.StatusBadGateway, "%s", err)
		return
	}

	WriteResponse(w, map[string]any{
		"saved":         schedule.LastArchive,
		"last_saved_at": schedule.LastSavedAt,
		"verified":      true,
	})
}

// FleetSaveAndStopHandler saves the world into an archive and then stops every server.
//
// Saved first and stopped after: the archive is the state of the world, so what the servers drop on
// the way out is the ticks since the save and nothing that was only in memory.
func FleetSaveAndStopHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	_ = decodeBody(r, &body)

	schedule, err := saveWorld("manual")
	if err != nil {
		fail(w, http.StatusBadGateway, "%s", err)
		return
	}

	// Killed rather than stopped: the save is already on disk and in the archive, and a stop would
	// write it all out a second time for nothing.
	stopped := fleetAction("/kill", map[string]string{}, nodes.WriteTimeout, true)

	WriteResponse(w, map[string]any{
		"saved":         schedule.LastArchive,
		"last_saved_at": schedule.LastSavedAt,
		"stopped":       stopped,
	})
}

// saveWorld is the one sequence every save uses, whatever asked for it.
//
// Paused for its whole length: a world that is being written while it moves is not one moment
// either, and the pause is what makes the six saves the same state rather than six neighbouring
// ones. Unpaused on the way out whatever happened, because a save that failed must not leave a
// fleet nobody can play.
func saveWorld(kind string) (saveSchedule, error) {
	saveMu.Lock()
	// A scheduled save can land while a start or a manual save is still writing. Serialise
	// the calls instead of failing the second one: every server is paused by the first save
	// anyway, so the caller only has to wait for that one to finish.
	for saveRunning {
		saveMu.Unlock()
		time.Sleep(500 * time.Millisecond)
		saveMu.Lock()
	}
	saveRunning = true
	saveMu.Unlock()

	defer func() {
		saveMu.Lock()
		saveRunning = false
		saveMu.Unlock()
	}()

	servers := registry.Hosted()

	running := 0
	stopped := []string{}
	for _, node := range servers {
		if isRunning(node.ID) {
			running++
		} else {
			stopped = append(stopped, node.ID)
		}
	}
	if running == 0 {
		return saveSchedule{}, fmt.Errorf("no server is running, so there is nothing to save")
	}
	if len(stopped) > 0 {
		sort.Strings(stopped)
		return saveSchedule{}, fmt.Errorf("the world cannot be saved while %s stopped", strings.Join(stopped, ", "))
	}

	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "manual"
	}
	name := fmt.Sprintf("%s-%s", filepath.Base(kind), time.Now().UTC().Format("20060102-150405"))

	fleetAction("/pause", map[string]bool{"paused": true}, nodes.WriteTimeout, true)
	err := takeFleetSave(name)
	unpaused := fleetAction("/pause", map[string]bool{"paused": false}, nodes.WriteTimeout, true)
	log.Printf("save: unpaused %v", unpaused)

	if err != nil {
		return saveSchedule{}, fmt.Errorf("the world could not be written: %w", err)
	}

	schedule := loadSaveSchedule()
	schedule.LastSavedAt = time.Now()
	schedule.LastArchive = name
	if err := storeSaveSchedule(schedule); err != nil {
		return schedule, err
	}

	rotateAutosaves(effectiveRetention(schedule.Retention))
	log.Printf("save: %s is written and reads back whole (%d servers)", name, running)
	return schedule, nil
}

// saveNodeLive asks one running server to write its own live save. It is the single-server
// counterpart to saveWorld: a restart or a version change of one instance must not require
// the other five to be running, or a partially up fleet could never recover a server.
func saveNodeLive(node nodes.Node) error {
	if !isRunning(node.ID) {
		return nil
	}

	answer, err := callMod(node, "save", map[string]any{"name": node.ID})
	if err == nil {
		var reply struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if json.NewDecoder(strings.NewReader(string(answer))).Decode(&reply) == nil && reply.OK {
			return nil
		}
		if reply.Error != "" {
			return fmt.Errorf("%s refused its save: %s", node.ID, reply.Error)
		}
	}

	// Older mod builds have no save call. The console command writes the instance's own
	// live save.
	if err := registry.Post(node, "/save", map[string]string{}, nil, nodes.WriteTimeout); err != nil {
		return fmt.Errorf("%s did not save: %w", node.ID, err)
	}
	return nil
}

// effectiveRetention is how many scheduled bundles a profile keeps. Manual and import
// bundles are never rotated.
func effectiveRetention(value int) int {
	if value <= 0 {
		return 10
	}
	return value
}

// rotateAutosaves keeps the newest scheduled bundles and deletes the rest.
func rotateAutosaves(keep int) {
	entries, err := os.ReadDir(fleetSavesDir())
	if err != nil {
		return
	}

	type bundle struct {
		name string
		at   time.Time
	}
	bundles := []bundle{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "auto-") || !strings.HasSuffix(entry.Name(), ".zip") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		bundles = append(bundles, bundle{name: entry.Name(), at: info.ModTime()})
	}

	sort.Slice(bundles, func(i, j int) bool { return bundles[i].at.After(bundles[j].at) })
	for i := keep; i < len(bundles); i++ {
		if err := os.Remove(filepath.Join(fleetSavesDir(), bundles[i].name)); err != nil {
			log.Printf("save: could not remove old autosave %s: %v", bundles[i].name, err)
		}
	}
}

// verifyArchive reads an archive back and fails if it is not whole.
//
// The archive is the only copy of a moment of the world, and a truncated one is worse than none at
// all: it opens, it looks like a save, and nothing is wrong until somebody loads it. Reading every
// entry to its end is what checks the CRC on each of them, which is the only way to know the bytes
// survived the trip from six servers into one file.
func verifyArchive(path string, expected []string) error {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("the archive cannot be opened: %w", err)
	}
	defer reader.Close()

	found := map[string]bool{}
	for _, file := range reader.File {
		found[file.Name] = true

		handle, err := file.Open()
		if err != nil {
			return fmt.Errorf("%s in the archive cannot be read: %w", file.Name, err)
		}
		_, err = io.Copy(io.Discard, handle)
		handle.Close()
		if err != nil {
			return fmt.Errorf("%s in the archive is damaged: %w", file.Name, err)
		}
	}

	for _, name := range expected {
		if !found[name] {
			return fmt.Errorf("%s is missing from the archive, so it is not the whole world", name)
		}
	}

	return nil
}

// waitForSaves waits until every server's newest save is newer than when the save was asked for.
//
// The node answers when the game's save command has returned, and the game writes the file before
// it answers -- but the file is on another machine's disk, and an archive built from a file that is
// a moment behind is an archive with one planet in the past. So the file itself is what is waited
// for, not the reply.
func waitForSaves(started time.Time, servers []nodes.Node) error {
	deadline := time.Now().Add(3 * time.Minute)

	for _, node := range servers {
		live := filepath.Join(profileSavesDir(), node.ID+".zip")
		for {
			info, err := os.Stat(live)
			if err == nil && info.ModTime().After(started) {
				break
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("%s has not written a newer %s than the save started", node.ID, filepath.Base(live))
			}
			time.Sleep(time.Second)
		}
	}
	return nil
}

// StartSaveSchedule runs the manager's own autosave.
//
// A save is minutes of work across six servers, so the schedule is checked often and fires rarely,
// and one that cannot run -- the fleet is stopped, a save is already running -- is skipped rather
// than queued: the next check will find the world where it is.
func StartSaveSchedule() {
	safego.Go("the save schedule", func() {
		for {
			time.Sleep(30 * time.Second)

			// One bad check is a log line; the schedule carries on.
			safego.Do("a scheduled save", checkSaveSchedule)
		}
	})
}

func checkSaveSchedule() {
	if activeProfileIsSingle() {
		// Plain Factorio owns its own autosave. There is no fleet bundle to write here.
		return
	}
	schedule := loadSaveSchedule()
	if schedule.IntervalMinutes <= 0 || schedule.LastSavedAt.IsZero() {
		return
	}
	if time.Since(schedule.LastSavedAt) < time.Duration(schedule.IntervalMinutes)*time.Minute {
		return
	}

	saveMu.Lock()
	busy := saveRunning
	saveMu.Unlock()
	if busy {
		return
	}

	log.Printf("save schedule: %s since the last save, saving the world",
		time.Since(schedule.LastSavedAt).Round(time.Minute))

	if _, err := saveWorld("auto"); err != nil {
		log.Printf("save schedule: %v", err)
	}
}
