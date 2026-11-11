package api

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// Renaming and deleting profiles are the two destructive profile operations. Rename is safe
// once the fleet is stopped; delete is deliberately gated by an eight-digit challenge that the
// server issues and verifies, so a stray click or a stale tab cannot remove a world.

type deleteChallenge struct {
	code      string
	expiresAt time.Time
}

var (
	deleteChallengeMu sync.Mutex
	deleteChallenges  = map[string]deleteChallenge{}
)

const deleteChallengeLifetime = 10 * time.Minute

func newDeleteCode() (string, error) {
	// Exactly eight digits. The old bound allowed 1,000,000,000, which is ten digits
	// wide, while the confirm field accepts eight; %08d padded but never clamped it.
	limit := big.NewInt(90_000_000)
	value, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%08d", value.Int64()+10_000_000), nil
}

// RenameProfileHandler changes a profile's directory name and keeps the active pointer and
// profile.json in step. The fleet must be stopped for the active profile because its runtime
// paths point into that directory.
func RenameProfileHandler(w http.ResponseWriter, r *http.Request) {
	if !hasActiveProfile() {
		fail(w, http.StatusConflict, "no profile is selected")
		return
	}
	name := muxVar(r, "profile")
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, http.StatusBadRequest, "a new profile name is required")
		return
	}
	if !profile.ValidName(body.Name) {
		fail(w, http.StatusBadRequest, "a profile name is lowercase letters, digits, hyphens and underscores, up to 63 characters")
		return
	}
	if name == activeProfile().Name && firstRunningHosted() != "" {
		fail(w, http.StatusConflict, "stop the fleet before renaming the active profile")
		return
	}
	if err := profile.Rename(name, body.Name); err != nil {
		fail(w, http.StatusConflict, "%s", err)
		return
	}
	if name == activeProfile().Name {
		paths, err := profile.Active()
		if err != nil {
			fail(w, http.StatusInternalServerError, "%s", err)
			return
		}
		setCurrentProfile(paths)
	}
	WriteResponse(w, map[string]string{"name": body.Name})
}

// DeleteChallengeHandler issues the code that DELETE must repeat. It is server-side so the
// confirmation cannot be bypassed by calling the endpoint directly.
func DeleteChallengeHandler(w http.ResponseWriter, r *http.Request) {
	name := muxVar(r, "profile")
	if _, err := profile.Active(); err == nil && name == activeProfile().Name && firstRunningHosted() != "" {
		fail(w, http.StatusConflict, "stop the fleet before deleting the active profile")
		return
	}
	if !profile.ValidName(name) {
		fail(w, http.StatusBadRequest, "invalid profile name")
		return
	}
	if _, err := profile.LoadMeta(profile.PathsFor(name)); err != nil {
		fail(w, http.StatusNotFound, "no profile called %q", name)
		return
	}

	code, err := newDeleteCode()
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not generate a confirmation code")
		return
	}
	expires := time.Now().Add(deleteChallengeLifetime)
	deleteChallengeMu.Lock()
	deleteChallenges[name] = deleteChallenge{code: code, expiresAt: expires}
	deleteChallengeMu.Unlock()

	WriteResponse(w, map[string]any{
		"profile":    name,
		"code":       code,
		"expires_at": expires,
	})
}

func consumeDeleteChallenge(name, code string) bool {
	deleteChallengeMu.Lock()
	defer deleteChallengeMu.Unlock()
	challenge, found := deleteChallenges[name]
	if !found {
		return false
	}
	if time.Now().After(challenge.expiresAt) {
		delete(deleteChallenges, name)
		return false
	}
	// A wrong attempt must not burn the code: the modal keeps the same code and the user
	// can correct a typo without reopening it.
	if challenge.code != code {
		return false
	}
	delete(deleteChallenges, name)
	return true
}

// DeleteProfileHandler removes a profile after the challenge. The active profile is allowed
// only with the fleet stopped; deleting it clears the active pointer, leaving the manager in
// its intentional no-profile state.
func DeleteProfileHandler(w http.ResponseWriter, r *http.Request) {
	name := muxVar(r, "profile")
	var body struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Code == "" {
		body.Code = r.URL.Query().Get("code")
	}
	if !consumeDeleteChallenge(name, body.Code) {
		fail(w, http.StatusBadRequest, "the confirmation code is missing, wrong or expired")
		return
	}

	activeName := ""
	if active, err := profile.Active(); err == nil {
		activeName = active.Name
	}
	if activeName == name {
		if firstRunningHosted() != "" {
			fail(w, http.StatusConflict, "stop the fleet before deleting the active profile")
			return
		}
		if err := profile.DeleteActive(name); err != nil {
			fail(w, http.StatusConflict, "%s", err)
			return
		}
		setCurrentProfile(profile.Paths{})
		canonical.Server = nil
		canonical.Game = nil
		resetForProfile()
		log.Printf("profile: deleted active profile %s; no profile selected", name)
	} else {
		if err := profile.Delete(name); err != nil {
			status := http.StatusConflict
			if os.IsNotExist(err) {
				status = http.StatusNotFound
			}
			fail(w, status, "%s", err)
			return
		}
	}
	WriteResponse(w, map[string]string{"removed": name})
}
