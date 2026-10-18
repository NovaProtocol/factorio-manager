package api

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// What each server opens when a world is loaded.
//
// Loading an archive puts that world back on all six servers and starts them, and which *file*
// each one opens is not the archive's business: a server's own newest save can be ahead of the
// copy the archive holds for it, and after a conversion the plain save a server has is the one
// its planet was cut into. So the choice is kept per server, beside the dial addresses, and the
// load applies it: the archive decides what the world is, this decides what each server opens.
const (
	// The copy inside the archive being loaded, which is what a load has always used.
	loadChoiceArchive = "archive"
	// Whatever that server's own newest save happens to be.
	loadChoiceLatest = "latest"
)

// The choices survive a manager restart, which they have to: a load is rare, and re-stating six
// of them every time is exactly what this removes.
const loadChoicesFile = "loads.json"

func loadChoices() map[string]string {
	raw, err := os.ReadFile(statePath(loadChoicesFile))
	if err != nil {
		return map[string]string{}
	}

	out := map[string]string{}
	if err := json.Unmarshal(raw, &out); err != nil {
		log.Printf("load choices: unreadable, ignoring: %v", err)
		return map[string]string{}
	}
	return out
}

// loadChoiceFor is what one server opens: the archive's own copy for it unless the owner has
// said otherwise.
func loadChoiceFor(id string) string {
	choice := strings.TrimSpace(loadChoices()[id])
	if choice == "" {
		return loadChoiceArchive
	}
	return choice
}

func setLoadChoice(id, choice string) error {
	choices := loadChoices()

	// The archive is what a server opens when it is told nothing, so it is stored as nothing
	// rather than as a third state to keep in step.
	if choice == "" || choice == loadChoiceArchive {
		delete(choices, id)
	} else {
		choices[id] = choice
	}

	encoded, err := json.MarshalIndent(choices, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(statePath(loadChoicesFile), encoded, 0o644)
}

// saveToOpen is the name a load hands a node when it starts it: the copy from the archive for
// that server, an empty name for "your own newest", or the save it has been pointed at.
func saveToOpen(id string) string {
	switch choice := loadChoiceFor(id); choice {
	case loadChoiceLatest:
		// An empty name is what asks a node for its own newest save.
		return ""
	case loadChoiceArchive:
		return id + ".zip"
	default:
		return choice
	}
}

// loadTarget is one row of the Load panel: what that server will open, and what it could open
// instead.
type loadTarget struct {
	ID     string   `json:"id"`
	Choice string   `json:"choice"`
	Saves  []string `json:"saves"`
	Error  string   `json:"error,omitempty"`
}

// FleetLoadChoicesHandler answers what every server opens on the next load, and which saves each
// one could open instead.
//
// The saves are asked of each node, because they are that server's own files. A server that
// cannot be reached says so in its own row rather than emptying the page: its choice is still
// known and can still be set.
func FleetLoadChoicesHandler(w http.ResponseWriter, r *http.Request) {
	out := []loadTarget{}

	for _, node := range registry.List() {
		target := loadTarget{ID: node.ID, Choice: loadChoiceFor(node.ID), Saves: []string{}}

		var entries []nodes.FileEntry
		if err := registry.Read(node, "/saves", &entries); err != nil {
			target.Error = err.Error()
		} else {
			for _, entry := range entries {
				if !entry.IsDir {
					target.Saves = append(target.Saves, entry.Name)
				}
			}
			sort.Strings(target.Saves)
		}

		out = append(out, target)
	}

	WriteResponse(w, out)
}

// FleetLoadChoiceHandler sets what one server opens.
//
// A named save is checked against that server's own list, so a typo is refused here rather than
// becoming a server that fails to start in the middle of a load.
func FleetLoadChoiceHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Choice string `json:"choice"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}

	node, known := registry.Get(body.ID)
	if !known {
		fail(w, http.StatusNotFound, "no server called %q", body.ID)
		return
	}

	choice := strings.TrimSpace(body.Choice)
	if choice != "" && choice != loadChoiceArchive && choice != loadChoiceLatest && !saveExistsOn(node, choice) {
		fail(w, http.StatusNotFound, "%s has no save called %q", node.ID, choice)
		return
	}

	if err := setLoadChoice(node.ID, choice); err != nil {
		fail(w, http.StatusInternalServerError, "%s", err)
		return
	}

	log.Printf("load choices: %s opens %s on the next load", node.ID, loadChoiceFor(node.ID))
	WriteResponse(w, map[string]string{"id": node.ID, "choice": loadChoiceFor(node.ID)})
}

// saveExistsOn asks the node, because a server's saves are that server's files.
func saveExistsOn(node nodes.Node, name string) bool {
	var entries []nodes.FileEntry
	if err := registry.Read(node, "/saves", &entries); err != nil {
		return false
	}

	for _, entry := range entries {
		if !entry.IsDir && entry.Name == name {
			return true
		}
	}
	return false
}
