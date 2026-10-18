package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/factorio"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/gorilla/mux"
)

// The pages that are about one server.
//
// Every handler here answers from the node named in the path and never from this
// machine: the manager has no game, no saves directory and no settings file of its
// own. What it does have is the code that reads what those files mean, and that is
// what these handlers are -- a fetch from the node, then the decode.

// ListSaves reports the selected server's saves.
func ListSaves(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var entries []nodes.FileEntry
	if err := registry.Read(node, "/saves", &entries); err != nil {
		resp = fmt.Sprintf("Error listing save files: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	saves := []Save{}
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		saves = append(saves, Save{Name: entry.Name, LastMod: entry.ModTime, Size: entry.Size})
	}

	// The start form offers "load the latest" as its own choice, which is how a
	// restart resumes where the world was rather than where it was last written.
	if latest, err := strconv.ParseBool(r.URL.Query().Get("latest")); err == nil && latest && len(saves) != 0 {
		newest := newestOf(saves)
		newest.Name = fmt.Sprintf("Load Latest (%s)", newest.Name)
		saves = append(saves, newest)
	}

	resp = saves
}

// Save is one save file, as the interface lists it.
type Save struct {
	Name    string    `json:"name"`
	LastMod time.Time `json:"last_mod"`
	Size    int64     `json:"size"`
}

func newestOf(saves []Save) Save {
	newest := Save{}
	for _, save := range saves {
		if save.LastMod.After(newest.LastMod) {
			newest = save
		}
	}
	return newest
}

func DLSave(w http.ResponseWriter, r *http.Request) {
	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	name := mux.Vars(r)["save"]

	// The node's saves are zip files and it is asked for them by file name, so a link that
	// leaves off the extension is completed rather than answered with a 404.
	if !strings.HasSuffix(name, ".zip") {
		name += ".zip"
	}

	response, err := registry.Stream(node, "/saves/"+name, nodes.ReadTimeout)
	if err != nil {
		fail(w, http.StatusNotFound, "cannot download %s: %s", name, err)
		return
	}
	defer response.Body.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", name))

	if _, err := io.Copy(w, response.Body); err != nil {
		log.Printf("streaming %s from %s failed: %v", name, node.ID, err)
	}
}

// UploadSave puts a save on the selected server.
//
// The bytes only pass through: the manager has no saves directory, so it forwards
// them to the node that owns one.
func UploadSave(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	reader, err := r.MultipartReader()
	if err != nil {
		resp = fmt.Sprintf("cannot read the upload: %s", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			resp = fmt.Sprintf("cannot read the upload: %s", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		if part.FormName() != "savefile" {
			part.Close()
			continue
		}

		name := filepath.Base(part.FileName())
		if !strings.HasSuffix(name, ".zip") {
			part.Close()
			resp = fmt.Sprintf("Fileformat of %s is not allowed", part.FileName())
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}

		if err := registry.Put(node, "/saves/"+name, part, nil, nodes.WriteTimeout); err != nil {
			part.Close()
			resp = fmt.Sprintf("could not upload %s: %s", name, err)
			log.Println(resp)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		part.Close()
	}

	resp = "Uploading files successful"
}

func RemoveSave(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	name := mux.Vars(r)["save"]
	if err := registry.Delete(node, "/saves/"+name, nodes.WriteTimeout); err != nil {
		resp = fmt.Sprintf("Error removing save {%s}: %s", name, err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = fmt.Sprintf("Removed save: %s", name)
}

// CreateSaveHandler asks the node to run the game with --create.
func CreateSaveHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	name := mux.Vars(r)["save"]
	if name == "" {
		resp = "Error creating save, no save name provided"
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	var result map[string]string
	if err := registry.Post(node, "/save/create", map[string]string{"name": name}, &result, nodes.WriteTimeout); err != nil {
		resp = fmt.Sprintf("Error creating save {%s}: %s", name, err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = fmt.Sprintf("Save %s created successfully", name)
}

// SaveInfoHandler reads what a save says about itself: the version that wrote it
// and the mods it expects, out of the header inside the archive.
//
// The header is a plain byte stream with nothing local about it, so the manager
// decodes it -- but the archive member comes from the node, because sending a whole
// save to read its first few kilobytes would be waste on every page load.
func SaveInfoHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	header, err := readSaveHeader(node, mux.Vars(r)["save"])
	if err != nil {
		resp = err.Error()
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = header
}

// readSaveHeader pulls a save's level data out of the archive and decodes it.
//
// Two member names, because a save carries one or the other: a world saved by an
// older build has level-init.dat and no level.dat, and asking for only the modern
// name makes those saves look unreadable.
func readSaveHeader(node nodes.Node, save string) (factorio.SaveHeader, error) {
	var header factorio.SaveHeader
	var firstErr error

	for _, member := range []string{"level.dat", "level-init.dat"} {
		response, err := registry.Stream(node, "/saves/"+save+"/level?member="+memberName(member), nodes.ReadTimeout)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("cannot open save level file: %v", err)
			}
			continue
		}

		decodeErr := header.ReadHeader(response.Body)
		response.Body.Close()

		if decodeErr == nil {
			return header, nil
		}
		if firstErr == nil {
			firstErr = fmt.Errorf("cannot read save header: %v", decodeErr)
		}
	}

	return header, firstErr
}

// memberName maps a zip member onto the name the node's endpoint expects.
func memberName(member string) string {
	if member == "level.dat" {
		return "level"
	}
	return "level-init"
}

// LogTail returns the last lines of the selected server's own game log.
func LogTail(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var lines []string
	if err := registry.Read(node, "/log/tail", &lines); err != nil {
		resp = fmt.Sprintf("Could not read the log: %s", err)
		return
	}

	if lines == nil {
		lines = []string{}
	}
	resp = lines
}

// LoadConfig returns the selected server's config.ini, parsed.
func LoadConfig(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	contents, err := fetchConfigINI(node)
	if err != nil {
		resp = fmt.Sprintf("Could not retrieve config.ini: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = contents
}

func fetchConfigINI(node nodes.Node) (map[string]map[string]string, error) {
	var body struct {
		Contents string `json:"contents"`
	}
	if err := registry.Read(node, "/config", &body); err != nil {
		return nil, err
	}

	return factorio.LoadConfig([]byte(body.Contents))
}

// StartServer starts the selected server, optionally on a named save.
func StartServer(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var request struct {
		SaveFile string `json:"savefile"`
		Version  string `json:"version"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	// "Load Latest (...)" is the interface's own way of saying "no particular save",
	// which is what the node does when it is given none.
	save := request.SaveFile
	if strings.HasPrefix(save, "Load Latest") {
		save = ""
	}

	payload := map[string]string{}
	if save != "" {
		payload["save"] = save
	}
	if request.Version != "" {
		payload["version"] = request.Version
	}

	if err := registry.Post(node, "/start", payload, nil, nodes.LifecycleTimeout); err != nil {
		resp = fmt.Sprintf("Error starting the server: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = fmt.Sprintf("Factorio server with save: %s started on %s", save, node.Name)
	log.Println(resp)
}

func StopServer(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	if err := registry.Post(node, "/stop", map[string]string{}, nil, nodes.LifecycleTimeout); err != nil {
		resp = fmt.Sprintf("Error stopping the server: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = "Factorio server stopped"
	log.Println(resp)
}

func KillServer(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	if err := registry.Post(node, "/kill", map[string]string{}, nil, nodes.WriteTimeout); err != nil {
		resp = fmt.Sprintf("Error killing the server: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = "Factorio server killed"
	log.Println(resp)
}

// CheckServer is the status every page reads, including the sidebar.
func CheckServer(w http.ResponseWriter, r *http.Request) {
	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	health, err := registry.Health(node)
	if err != nil {
		WriteResponse(w, ServerStatus{Node: node, Reachable: false, Error: err.Error()})
		return
	}

	WriteResponse(w, ServerStatus{
		Node:           node,
		Reachable:      true,
		Running:        health.Running,
		FacVersion:     health.Version,
		BaseModVersion: health.BaseModVersion,
		UptimeSec:      health.UptimeSec,
		GamePort:       health.GamePort,
		RCONPort:       health.RCONPort,
		Identified:     health.Identified,
	})
}

// ServerStatus is the shape the interface's own status calls read. It is not the
// node's health verbatim: the field names are the ones the existing pages use.
type ServerStatus struct {
	nodes.Node
	Reachable      bool   `json:"reachable"`
	Running        bool   `json:"running"`
	FacVersion     string `json:"fac_version"`
	BaseModVersion string `json:"base_mod_version"`
	UptimeSec      int    `json:"uptime_seconds"`
	GamePort       int    `json:"port"`
	RCONPort       int    `json:"rcon_port"`
	Identified     bool   `json:"identified"`
	Error          string `json:"error,omitempty"`
}

func FactorioVersion(w http.ResponseWriter, r *http.Request) {
	resp := map[string]string{}

	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	health, err := registry.Health(node)
	if err != nil {
		resp["version"] = ""
		return
	}

	resp["version"] = health.Version
	resp["base_mod_version"] = health.BaseModVersion
}

// GetServerSettings returns the server-settings.json of the selected server.
func GetServerSettings(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	settings, err := fetchServerSettings(node)
	if err != nil {
		resp = fmt.Sprintf("Could not read the server settings: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = settings
	log.Printf("Sent server settings response for %s", node.ID)
}

func fetchServerSettings(node nodes.Node) (map[string]interface{}, error) {
	response, err := registry.Stream(node, "/settings", nodes.ReadTimeout)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}

	settings := map[string]interface{}{}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return settings, nil
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, fmt.Errorf("could not read the server settings: %v", err)
	}

	return settings, nil
}

func UpdateServerSettings(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	body, resp, err := ReadRequestBody(w, r)
	if err != nil {
		return
	}

	var settings map[string]interface{}
	if err := json.Unmarshal(body, &settings); err != nil {
		resp = fmt.Sprintf("Error unmarhaling server settings JSON: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	if err := registry.Put(node, "/settings", strings.NewReader(string(body)), nil, nodes.WriteTimeout); err != nil {
		resp = fmt.Sprintf("Failed to save server settings: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	// Admins live in their own file, which the game reads from its own directory.
	// They are written separately rather than as part of the settings, because that
	// is where the game looks for them.
	if admins, ok := settings["admins"]; ok {
		encoded, err := json.Marshal(admins)
		if err != nil {
			resp = fmt.Sprintf("Failed to marshal admins: %s", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		if err := registry.Put(node, "/adminlist", strings.NewReader(string(encoded)), nil, nodes.WriteTimeout); err != nil {
			resp = fmt.Sprintf("Failed to save admins: %s", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}

	log.Printf("Saved server settings on %s", node.ID)
	resp = "Settings successfully saved"
}

// GetServerSettingsDefaults returns the values the game ships in its own
// server-settings.example.json, so a field still holding its default can be marked.
func GetServerSettingsDefaults(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	response, err := registry.Stream(node, "/settings/defaults", nodes.ReadTimeout)
	if err != nil {
		resp = err.Error()
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		resp = err.Error()
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	defaults, err := factorio.ServerSettingsDefaults(raw)
	if err != nil {
		resp = err.Error()
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = defaults
}

// GameSettingsHandler returns the settings the game itself keeps in
// mod-settings.dat, grouped by the three sections Factorio uses, with each setting's
// declaration attached so the editor knows what is allowed.
func GameSettingsHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	raw, found, err := fetchModSettingsBytes(node)
	if err != nil {
		resp = err.Error()
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	var settings *factorio.ModSettings
	if found {
		settings, err = factorio.ParseModSettings(raw)
		if err != nil {
			resp = fmt.Sprintf("cannot read mod-settings.dat: %v", err)
			log.Println(resp)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}

	sections := factorio.SettingsDict{}
	if settings != nil {
		sections = settings.Sections
	}

	reference := fetchSettingsReference(node)
	declarations := reference.SettingDeclarations()

	for i := range sections {
		entries, ok := sections[i].Value.(factorio.SettingsDict)
		if !ok {
			continue
		}

		for j := range entries {
			declaration, found := declarations[entries[j].Key]
			if !found {
				continue
			}

			if setting, ok := entries[j].Value.(factorio.SettingsDict); ok {
				setting.Set("declaration", declaration)
				entries[j].Value = setting
			}
		}

		sections[i].Value = entries
	}

	resp = map[string]interface{}{
		"path":     node.ID + ":mods/" + factorio.ModSettingsFile,
		"found":    settings != nil,
		"sections": sections,
		"reference": map[string]interface{}{
			// The node's own answer about whether it holds a reference at all, not
			// whether this request reached it.
			"present":  reference != nil && reference.Present,
			"current":  reference != nil && reference.Current,
			"settings": len(reference.SettingDeclarations()),
			"takenAt":  referenceTakenAt(reference),
		},
	}

	log.Printf("Sent game settings response for %s", node.ID)
}

// fetchSettingsReference asks the manager's own Factorio what the enabled mods declare.
//
// Running the game with --dump-data executes the mods' settings.lua in the game's own Lua,
// which is the only way to know what they actually declare rather than guessing at it. That
// used to be asked of a node, so a reference lookup depended on a server being up and
// reachable -- and the page had nothing to show when it was not, which is what "downloading :
// 404" was. The manager has its own Factorio and its own copy of the mods, so it does the
// dump itself, in its own workspace, and no node is involved.
func fetchSettingsReference(node nodes.Node) *factorio.SettingsReferenceResponse {
	dir := statePath("converter")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("settings reference: %v", err)
		return nil
	}

	command := exec.Command("/opt/fsm/factorio/bin/x64/factorio",
		"--dump-data", "--mod-directory", statePath("mods"))
	command.Dir = dir

	if output, err := command.CombinedOutput(); err != nil {
		log.Printf("settings reference: the game could not dump its data: %v (%s)",
			err, strings.TrimSpace(string(output)))
		return nil
	}

	// The game writes script-output under its own write path, which is the directory the
	// binary lives in rather than whatever the process was started in, so both are tried.
	var raw []byte
	var err error
	for _, candidate := range []string{
		filepath.Join(dir, "script-output", "mod-settings-dump.json"),
		filepath.Join("/opt/fsm/factorio", "script-output", "mod-settings-dump.json"),
	} {
		if raw, err = os.ReadFile(candidate); err == nil {
			break
		}
	}
	if err != nil {
		log.Printf("settings reference: the game wrote no dump: %v", err)
		return nil
	}

	parsed, err := factorio.ParseSettingsReference(raw)
	if err != nil {
		log.Printf("settings reference: the dump is unreadable: %v", err)
		return nil
	}
	return parsed
}

func referenceTakenAt(reference *factorio.SettingsReferenceResponse) string {
	if reference == nil || reference.Reference == nil {
		return ""
	}
	return reference.Reference.TakenAt.Format(time.RFC3339)
}

// fetchModSettingsBytes pulls mod-settings.dat from the node.
//
// The game writes it beside the mods whose settings it holds. No file is not a
// failure: the game only writes one once it has run with mods that declare settings.
func fetchModSettingsBytes(node nodes.Node) ([]byte, bool, error) {
	response, err := registry.Stream(node, "/game-settings", nodes.ReadTimeout)
	if err != nil {
		return nil, false, nil
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, false, err
	}
	if len(raw) == 0 {
		return nil, false, nil
	}

	return raw, true, nil
}

// SaveGameSettingsHandler writes changed settings back to mod-settings.dat.
//
// Only the value inside an existing setting is touched, an undeclared setting is
// refused unless the caller forces it, and the previous file is kept as a backup --
// which the manager does by sending the old bytes to a second path before it sends
// the new ones.
func SaveGameSettingsHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var request struct {
		Changes []struct {
			Section string `json:"section"`
			Name    string `json:"name"`
			Value   string `json:"value"`
			Force   bool   `json:"force"`
		} `json:"changes"`
	}
	if _, err := ReadFromRequestBody(w, r, &request); err != nil {
		return
	}

	current, found, err := fetchModSettingsBytes(node)
	if err != nil {
		resp = err.Error()
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !found {
		resp = fmt.Sprintf("there is no %s on %s to write to", factorio.ModSettingsFile, node.ID)
		w.WriteHeader(http.StatusNotFound)
		return
	}

	settings, err := factorio.ParseModSettings(current)
	if err != nil {
		resp = fmt.Sprintf("cannot read %s: %v", factorio.ModSettingsFile, err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	// Declarations come from the game's own dump, so a setting counts as known only
	// when an enabled mod really declares it.
	declarations := fetchSettingsReference(node).SettingDeclarations()

	for _, change := range request.Changes {
		declaration, known := declarations[change.Name]

		if !known && !change.Force {
			resp = fmt.Sprintf("%s is not declared by any installed mod, so its type is unknown", change.Name)
			w.WriteHeader(http.StatusConflict)
			return
		}

		if err := factorio.ApplySettingChange(settings, declaration, known, change.Section, change.Name, change.Value); err != nil {
			resp = err.Error()
			log.Println(resp)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}

	encoded, err := factorio.EncodeModSettings(settings)
	if err != nil {
		resp = fmt.Sprintf("cannot encode the settings: %v", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	backup := "mods/" + factorio.ModSettingsFile + ".bak"
	if err := registry.Put(node, "/files/mods/"+factorio.ModSettingsFile+".bak", strings.NewReader(string(current)), nil, nodes.WriteTimeout); err != nil {
		log.Printf("could not write the backup %s on %s: %v", backup, node.ID, err)
		backup = ""
	}

	if err := registry.Put(node, "/files/mods/"+factorio.ModSettingsFile, strings.NewReader(string(encoded)), nil, nodes.WriteTimeout); err != nil {
		resp = fmt.Sprintf("could not write %s: %v", factorio.ModSettingsFile, err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = map[string]interface{}{
		"written": len(request.Changes),
		"backup":  backup,
		"path":    node.ID + ":mods/" + factorio.ModSettingsFile,
	}

	log.Printf("Wrote %d mod setting(s) to %s", len(request.Changes), node.ID)
}

// DumpGameSettingsHandler runs the game with --dump-data on the selected server.
//
// The game then evaluates every enabled mod's settings.lua itself and reports the
// settings, which becomes the reference the editor checks values against. It has a
// second effect worth knowing: if mod-settings.dat is missing, the game writes it
// while doing this, so the same button also pre-generates the file.
func DumpGameSettingsHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var reference factorio.SettingsReference
	if err := registry.Post(node, "/settings-reference/dump", map[string]string{}, &reference, nodes.WriteTimeout); err != nil {
		resp = err.Error()
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	// Mods is the staleness key, which also carries the installed file names, so
	// count only the entries that are mod names.
	enabled := 0
	for _, entry := range reference.Mods {
		if !strings.HasPrefix(entry, "file:") {
			enabled++
		}
	}

	resp = map[string]interface{}{
		"settings":     len(reference.Settings),
		"mods":         enabled,
		"takenAt":      reference.TakenAt.Format(time.RFC3339),
		"settingsFile": node.ID + ":mods/" + factorio.ModSettingsFile,
	}

	log.Printf("Dumped the settings reference for %s: %d settings", node.ID, len(reference.Settings))
}

// NodeCommandHandler runs one console line on the selected server.
//
// The console page talks to this over HTTP rather than through the websocket: the
// websocket carries every node's log into one room, and a command needs to name the
// server it is for.
func NodeCommandHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}
	defer func() { WriteResponse(w, resp) }()

	node, ok := mustNode(w, r)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var request struct {
		Command string `json:"command"`
	}
	if err := decodeBody(r, &request); err != nil || strings.TrimSpace(request.Command) == "" {
		resp = "a command is required"
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	var result map[string]string
	if err := registry.Post(node, "/command", map[string]string{"command": request.Command}, &result, nodes.WriteTimeout); err != nil {
		resp = err.Error()
		w.WriteHeader(http.StatusBadGateway)
		return
	}

	resp = result
}
