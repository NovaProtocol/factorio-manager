package api

import (
	"archive/zip"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// The Debug page is deliberately one entry now: the ledger. The old connector
// diagnostics live in the startup path and the Ledger check; keeping a second
// implementation on this page is how a check disagrees with the real sync.

type debugCheck struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func DebugChecksHandler(w http.ResponseWriter, r *http.Request) {
	if activeProfileIsSingle() {
		WriteResponse(w, []debugCheck{})
		return
	}
	WriteResponse(w, []debugCheck{{
		ID:   "ledger",
		Name: "Ledger",
		Description: "Check the connector ledger database and the ledger inside every fleet archive, " +
			"or rebuild it from a temporary tick-frozen instance. Rebuild never saves the temporary world.",
	}})
}

func DebugRunHandler(w http.ResponseWriter, r *http.Request) {
	if muxVar(r, "check") != "ledger" {
		fail(w, http.StatusNotFound, "no debug check called %q", muxVar(r, "check"))
		return
	}
	if activeProfileIsSingle() {
		fail(w, http.StatusConflict, "the connector ledger belongs to Multi Server profiles")
		return
	}
	if id := firstRunningHosted(); id != "" {
		fail(w, http.StatusConflict, "%s is running; stop the profile before checking or rebuilding the ledger", id)
		return
	}

	var body struct {
		Action string `json:"action"`
		Fix    bool   `json:"fix"`
	}
	_ = decodeBody(r, &body)
	if body.Action == "" {
		if body.Fix {
			body.Action = "rebuild"
		} else {
			body.Action = "check"
		}
	}

	switch body.Action {
	case "check":
		WriteResponse(w, ledgerCheck())
	case "rebuild":
		startLedgerRebuild(w, r)
	default:
		fail(w, http.StatusBadRequest, "unknown ledger action %q", body.Action)
	}
}

type debugResult struct {
	Check   string   `json:"check"`
	Fixed   bool     `json:"fixed"`
	Status  string   `json:"status"`
	Summary string   `json:"summary"`
	Details []string `json:"details"`
}

func ledgerCheck() debugResult {
	result := debugResult{Check: "ledger", Status: "ok", Details: []string{}}
	path := ledgerPath()
	if _, err := os.Stat(path); err != nil {
		result.Status = "error"
		result.Summary = "The active profile has no ledger database."
		result.Details = append(result.Details, "Expected: "+path)
		result.Details = append(result.Details, "Use Rebuild to create it from the active space save.")
		return result
	}

	result.Details = append(result.Details, "Database: "+path)
	if err := ledgerCheckDBFile(path); err != nil {
		result.Status = "error"
		result.Summary = "The ledger database is invalid."
		result.Details = append(result.Details, err.Error())
		return result
	}

	db, err := ledgerOpen()
	if err != nil {
		result.Status = "error"
		result.Summary = "The ledger database could not be opened."
		result.Details = append(result.Details, err.Error())
		return result
	}

	planets := ledgerExpectedPlanets()
	sort.Strings(planets)
	for _, planet := range planets {
		var cargo, requests, layout int64
		_ = db.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s", ledgerTable(planet, "cargo"))).Scan(&cargo)
		_ = db.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s", ledgerTable(planet, "requests"))).Scan(&requests)
		_ = db.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s", ledgerTable(planet, "layout"))).Scan(&layout)
		result.Details = append(result.Details,
			fmt.Sprintf("%s: %d cargo row(s), %d request row(s), %d layout row(s)", planet, cargo, requests, layout))
	}

	missing, checked := ledgerArchiveCoverage()
	if missing > 0 {
		result.Status = "warn"
		result.Summary = fmt.Sprintf("Ledger valid; %d of %d archive(s) still need a ledger.", missing, checked)
		for _, archive := range ledgerMissingArchives() {
			result.Details = append(result.Details, "missing ledger: "+archive)
		}
	} else {
		result.Summary = fmt.Sprintf("Ledger valid across %d planet(s) and %d archive(s).", len(planets), checked)
	}

	live := profileSavesDir()
	for _, planet := range planets {
		if _, err := os.Stat(filepath.Join(live, planet+".zip")); err != nil {
			result.Details = append(result.Details, fmt.Sprintf("%s: live save missing", planet))
		}
	}
	result.Details = append(result.Details, fmt.Sprintf("Checked: %s", time.Now().UTC().Format(time.RFC3339)))
	return result
}

// ledgerArchiveCoverage counts fleet archives that contain no ledger.db. It returns
// (missing, checked). A missing ledger is the condition the Debug Rebuild action repairs.
func ledgerArchiveCoverage() (int, int) {
	return len(ledgerMissingArchives()), ledgerArchiveCount()
}

func ledgerArchiveCount() int {
	entries, err := os.ReadDir(fleetSavesDir())
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".zip" {
			count++
		}
	}
	return count
}

func ledgerMissingArchives() []string {
	dir := fleetSavesDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	missing := []string{}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".zip" {
			continue
		}
		archive, err := zip.OpenReader(filepath.Join(dir, entry.Name()))
		if err != nil {
			missing = append(missing, entry.Name()+" (unreadable)")
			continue
		}
		found := false
		for _, file := range archive.File {
			if file.Name == "ledger.db" {
				found = true
				break
			}
		}
		archive.Close()
		if !found {
			missing = append(missing, entry.Name())
		}
	}
	return missing
}
