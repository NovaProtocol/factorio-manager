package api

import (
	"fmt"
	"log"
	"net/http"

	"github.com/OpenFactorioServerManager/factorio-server-manager/factorio"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
	"github.com/gorilla/mux"
)

// portalInstall is one mod the portal offers, resolved to a downloadable release.
type portalInstall struct {
	ModName     string
	DownloadURL string
	FileName    string
}

// addPortalMods puts portal releases into the fleet's set.
//
// The set carries the URL rather than the bytes: every node fetches the release for
// itself, which is also what makes a mod added once appear on servers that are not
// running yet.
func addPortalMods(mods []portalInstall) error {
	setMu.Lock()
	defer setMu.Unlock()

	set := loadModSet()

	for _, mod := range mods {
		name, version := splitModFileName(mod.FileName)
		if name == "" {
			name = mod.ModName
		}

		replaced := false
		for i := range set.Mods {
			if set.Mods[i].Name == name {
				set.Mods[i].Version = version
				set.Mods[i].URL = mod.DownloadURL
				set.Mods[i].Enabled = true
				replaced = true
				break
			}
		}

		if !replaced {
			set.Mods = append(set.Mods, FleetMod{
				Name:    name,
				Version: version,
				URL:     mod.DownloadURL,
				Enabled: true,
			})
		}
	}

	return saveModSet(set)
}

// baseVersionOf is the Factorio version a release is judged compatible against: the
// server the interface is looking at, or any running one when it named none. The
// manager has no game of its own to read it from.
func baseVersionOf(r *http.Request) factorio.Version {
	id := r.URL.Query().Get("node")

	if id != "" {
		if node, known := registry.Get(id); known {
			if health, err := registry.Health(node); err == nil {
				return parseBaseVersion(health.BaseModVersion)
			}
		}
	}

	for _, node := range registry.Hosted() {
		if health, err := registry.Health(node); err == nil && health.BaseModVersion != "" {
			return parseBaseVersion(health.BaseModVersion)
		}
	}

	return factorio.NilVersion
}

func parseBaseVersion(text string) factorio.Version {
	version := factorio.Version{}
	if err := version.UnmarshalText([]byte(text)); err != nil {
		return factorio.NilVersion
	}
	return version
}

func ModPortalListModsHandler(w http.ResponseWriter, r *http.Request) {
	var err error
	var resp interface{}

	defer func() {
		WriteResponse(w, resp)
	}()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var statusCode int
	resp, err, statusCode = factorio.ModPortalList()
	w.WriteHeader(statusCode)
	if err != nil {
		resp = fmt.Sprintf("Error in listing mods from mod portal: %s\nresponse: %+v", err, resp)
		log.Println(resp)
		return
	}
}

// ModPortalModInfoHandler returns JSON response with the mod details
func ModPortalModInfoHandler(w http.ResponseWriter, r *http.Request) {
	var err error
	var resp interface{}

	defer func() {
		WriteResponse(w, resp)
	}()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	vars := mux.Vars(r)
	modId := vars["mod"]

	var statusCode int
	resp, err, statusCode = factorio.ModPortalModDetails(modId, baseVersionOf(r))

	if err != nil {
		// The request worked; the portal just did not answer it. That is the difference between an
		// error and a question nobody could answer, and the interface asks this once per installed
		// mod -- so a portal that is unreachable used to mean a page of 500s and a console full of
		// them. The answer says so instead, and a mod nobody could check simply has no update.
		//
		// resp rather than writing here: the deferred write is the one that sends the body, and
		// writing twice puts two JSON objects in it.
		resp = map[string]any{"unavailable": true, "mod": modId, "reason": err.Error()}
		log.Printf("mod portal: no details for %s: %v", modId, err)
		return
	}

	w.WriteHeader(statusCode)
}

func ModPortalInstallHandler(w http.ResponseWriter, r *http.Request) {
	var err error
	var resp interface{}

	defer func() {
		WriteResponse(w, resp)
	}()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	// Get Data out of the request
	var data struct {
		DownloadURL string `json:"downloadUrl"`
		Filename    string `json:"fileName"`
		ModName     string `json:"modName"`
	}
	resp, err = ReadFromRequestBody(w, r, &data)
	if err != nil {
		return
	}

	if err := addPortalMods([]portalInstall{{
		ModName:     data.ModName,
		DownloadURL: data.DownloadURL,
		FileName:    data.Filename,
	}}); err != nil {
		resp = fmt.Sprintf("Error adding the mod to the fleet: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	safego.Go("a mod push", pushFleetMods)
	resp = fmt.Sprintf("Installed %s into the fleet's mod set", data.ModName)
}

// CredentialsStatus is what the credentials page renders: whether an account is
// stored, whose it is, the account data the stored credentials reach, and a
// message when they are present but the mod portal rejected them.
type CredentialsStatus struct {
	LoggedIn  bool     `json:"loggedIn"`
	Username  string   `json:"username"`
	Bookmarks []string `json:"bookmarks"`
	Error     string   `json:"error"`
}

func credentialsStatus(credentials factorio.Credentials, bookmarks []string, statusError string) CredentialsStatus {
	if bookmarks == nil {
		bookmarks = []string{}
	}

	return CredentialsStatus{
		LoggedIn:  credentials.Username != "" && credentials.Userkey != "",
		Username:  credentials.Username,
		Bookmarks: bookmarks,
		Error:     statusError,
	}
}

func ModPortalLoginHandler(w http.ResponseWriter, r *http.Request) {
	var err error
	var resp interface{}

	defer func() {
		WriteResponse(w, resp)
	}()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var data struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	resp, err = ReadFromRequestBody(w, r, &data)
	if err != nil {
		return
	}

	err, statusCode := factorio.FactorioLogin(data.Username, data.Password)
	if err != nil {
		resp = fmt.Sprintf("Error trying to login into Factorio: %s", err)
		log.Println(resp)
		w.WriteHeader(statusCode)
		return
	}

	// FactorioLogin stores the account. Report the same shape the status
	// endpoint does, so the page can render the result without a second call.
	credentials := factorio.Credentials{Username: data.Username, Userkey: ""}
	if _, err := credentials.Load(); err != nil {
		log.Printf("Error loading the stored credentials after login: %s", err)
	}

	bookmarks, bookmarksErr, _ := credentials.Bookmarks()
	if bookmarksErr != nil {
		resp = credentialsStatus(credentials, nil, bookmarksErr.Error())
		return
	}

	resp = credentialsStatus(credentials, bookmarks, "")
}

// ModPortalTokenLoginHandler stores a profile token directly, without trading a
// password for one. The token is the one shown on factorio.com/profile and is
// the same value the mod download uses as its `token` query parameter, so a
// token accepted here is immediately usable for gated downloads.
func ModPortalTokenLoginHandler(w http.ResponseWriter, r *http.Request) {
	var err error
	var resp interface{}

	defer func() {
		WriteResponse(w, resp)
	}()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var data struct {
		Username string `json:"username"`
		Token    string `json:"token"`
	}
	resp, err = ReadFromRequestBody(w, r, &data)
	if err != nil {
		return
	}

	if data.Username == "" || data.Token == "" {
		resp = "a username and a token are both required"
		log.Println(resp)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	credentials := factorio.Credentials{Username: data.Username, Userkey: data.Token}

	// Verify before storing, so an invalid token is never written to disk.
	bookmarks, err, statusCode := credentials.Bookmarks()
	if err != nil {
		resp = fmt.Sprintf("The mod portal rejected the token: %s", err)
		log.Println(resp)
		w.WriteHeader(statusCode)
		return
	}

	if err := credentials.Save(); err != nil {
		resp = fmt.Sprintf("Error saving the Factorio credentials: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	log.Printf("Stored Factorio mod portal token for user %q", data.Username)
	resp = credentialsStatus(credentials, bookmarks, "")
}

func ModPortalLoginStatusHandler(w http.ResponseWriter, r *http.Request) {
	var resp interface{}

	defer func() {
		WriteResponse(w, resp)
	}()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var credentials factorio.Credentials
	loggedIn, err := credentials.Load()
	if err != nil {
		resp = credentialsStatus(credentials, nil, err.Error())
		return
	}

	if !loggedIn {
		resp = credentialsStatus(credentials, nil, "")
		return
	}

	bookmarks, err, _ := credentials.Bookmarks()
	if err != nil {
		resp = credentialsStatus(credentials, nil, err.Error())
		return
	}

	resp = credentialsStatus(credentials, bookmarks, "")
}

func ModPortalLogoutHandler(w http.ResponseWriter, r *http.Request) {
	var err error
	var resp interface{}

	defer func() {
		WriteResponse(w, resp)
	}()

	var credentials factorio.Credentials
	err = credentials.Del()

	if err != nil {
		resp = fmt.Sprintf("Error on logging out of factorio: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = false
}

func ModPortalInstallMultipleHandler(w http.ResponseWriter, r *http.Request) {
	var err error
	var resp interface{}

	defer func() {
		WriteResponse(w, resp)
	}()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	var data []struct {
		Name    string           `json:"name"`
		Version factorio.Version `json:"version"`
	}
	resp, err = ReadFromRequestBody(w, r, &data)
	if err != nil {
		return
	}

	wanted := []portalInstall{}

	for _, datum := range data {
		// skip base mod because it is already included in factorio
		if datum.Name == "base" {
			continue
		}

		details, err, statusCode := factorio.ModPortalModDetails(datum.Name, baseVersionOf(r))
		if err != nil || statusCode != http.StatusOK {
			resp = fmt.Sprintf("Error in getting mod details from mod portal: %s", err)
			log.Println(resp)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		//find correct mod-version
		var found = false
		for _, release := range details.Releases {
			if release.Version.Equals(datum.Version) {
				found = true
				wanted = append(wanted, portalInstall{
					ModName:     details.Name,
					DownloadURL: release.DownloadURL,
					FileName:    release.FileName,
				})
				break
			}
		}
		if !found {
			resp = fmt.Sprintf("Version %s of %s is not on the portal", datum.Version, details.Name)
			log.Println(resp)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}

	if err := addPortalMods(wanted); err != nil {
		resp = fmt.Sprintf("Error adding the mods to the fleet: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	safego.Go("a mod push", pushFleetMods)
	resp = fmt.Sprintf("Installed %d mods into the fleet's mod set", len(wanted))
}
