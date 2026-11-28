package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// LedgerOverviewHandler is the read-only view behind Profile -> Ledger. It reports where
// the active profile's ledger lives, what the check says, and one row per planet. It never
// creates or changes the ledger.
type ledgerOverview struct {
	Path       string         `json:"path"`
	Exists     bool           `json:"exists"`
	SizeBytes  int64          `json:"size_bytes"`
	WALBytes   int64          `json:"wal_bytes"`
	Schema     int            `json:"schema"`
	UpdatedAt  string         `json:"updated_at,omitempty"`
	Status     string         `json:"status"`
	Summary    string         `json:"summary"`
	Details    []string       `json:"details,omitempty"`
	CargoRows  int64          `json:"cargo_rows"`
	CargoUnits int64          `json:"cargo_units"`
	ReqRows    int64          `json:"request_rows"`
	LayoutRows int64          `json:"layout_rows"`
	Planets    []ledgerPlanet `json:"planets"`
	Archives   ledgerArchives `json:"archives"`
	// The fleet's research levels: the highest any planet has reached, per level-based
	// technology. Held here rather than derived per request because a level is work a planet
	// really produced, and this is the ledger's copy of it.
	Research        []ledgerResearchLevel  `json:"research"`
	ResearchPlanets []ledgerResearchPlanet `json:"research_planets"`
}

type ledgerPlanet struct {
	Planet       string `json:"planet"`
	PlanetExists bool   `json:"planet_exists"`
	SpaceExists  bool   `json:"space_exists"`
	PlanetClock  uint64 `json:"planet_clock"`
	SpaceClock   uint64 `json:"space_clock"`
	Revision     int64  `json:"revision"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	CargoRows    int64  `json:"cargo_rows"`
	CargoUnits   int64  `json:"cargo_units"`
	RequestRows  int64  `json:"request_rows"`
	LayoutRows   int64  `json:"layout_rows"`
}

type ledgerArchives struct {
	Checked int      `json:"checked"`
	Missing []string `json:"missing"`
}

type ledgerCargoRequest struct {
	Section string `json:"section"`
	Count   int64  `json:"count"`
}

type ledgerCargoItem struct {
	Item      string               `json:"item"`
	Quality   string               `json:"quality"`
	Count     int64                `json:"count"`
	Requested int64                `json:"requested"`
	Requests  []ledgerCargoRequest `json:"requests,omitempty"`
}

// LedgerCargoHandler returns the raw cargo rows for one planet and one connector side.
// It is the detail view behind the Ledger page; the overview only carries counts.
func LedgerCargoHandler(w http.ResponseWriter, r *http.Request) {
	name := muxVar(r, "profile")
	if !hasActiveProfile() || activeProfile().Name != name {
		fail(w, http.StatusConflict, "open %s before viewing its ledger", name)
		return
	}
	meta, err := profile.LoadMeta(profile.PathsFor(name))
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not read %s: %v", name, err)
		return
	}
	if meta.Kind() != profile.TypeMulti {
		fail(w, http.StatusConflict, "the connector ledger belongs to Multi Server profiles")
		return
	}

	planet := r.URL.Query().Get("planet")
	side := r.URL.Query().Get("side")
	if side == "" {
		side = "planet"
	}
	if side != "planet" && side != "space" {
		fail(w, http.StatusBadRequest, "side must be planet or space")
		return
	}
	known := false
	for _, candidate := range ledgerExpectedPlanets() {
		if candidate == planet {
			known = true
			break
		}
	}
	if !known {
		fail(w, http.StatusBadRequest, "unknown planet %q", planet)
		return
	}

	db, err := ledgerOpen()
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not open the ledger: %v", err)
		return
	}
	rows, err := db.Query(fmt.Sprintf(`SELECT item,quality,count FROM %s WHERE side=? ORDER BY item,quality`,
		ledgerTable(planet, "cargo")), side)
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not read cargo: %v", err)
		return
	}
	defer rows.Close()

	items := []ledgerCargoItem{}
	byKey := map[string]int{}
	for rows.Next() {
		var item ledgerCargoItem
		if err := rows.Scan(&item.Item, &item.Quality, &item.Count); err != nil {
			continue
		}
		items = append(items, item)
		byKey[item.Item+"|"+item.Quality] = len(items) - 1
	}

	requestRows, err := db.Query(fmt.Sprintf(`SELECT item,quality,section,count FROM %s
		WHERE side=? ORDER BY item,quality,section`, ledgerTable(planet, "requests")), side)
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not read requests: %v", err)
		return
	}
	defer requestRows.Close()
	for requestRows.Next() {
		var item, quality, section string
		var requestCount int64
		if err := requestRows.Scan(&item, &quality, &section, &requestCount); err != nil {
			continue
		}
		key := item + "|" + quality
		index, known := byKey[key]
		if !known {
			items = append(items, ledgerCargoItem{Item: item, Quality: quality})
			index = len(items) - 1
			byKey[key] = index
		}
		items[index].Requested += requestCount
		items[index].Requests = append(items[index].Requests, ledgerCargoRequest{Section: section, Count: requestCount})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Item != items[j].Item {
			return items[i].Item < items[j].Item
		}
		return items[i].Quality < items[j].Quality
	})
	WriteResponse(w, map[string]any{"planet": planet, "side": side, "items": items})
}

func LedgerOverviewHandler(w http.ResponseWriter, r *http.Request) {
	name := muxVar(r, "profile")
	if !hasActiveProfile() || activeProfile().Name != name {
		fail(w, http.StatusConflict, "open %s before viewing its ledger", name)
		return
	}
	meta, err := profile.LoadMeta(profile.PathsFor(name))
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not read %s: %v", name, err)
		return
	}
	if meta.Kind() != profile.TypeMulti {
		fail(w, http.StatusConflict, "the connector ledger belongs to Multi Server profiles")
		return
	}

	check := ledgerCheck()
	overview := ledgerOverview{
		Path:    ledgerPath(),
		Status:  check.Status,
		Summary: check.Summary,
		Details: check.Details,
		Planets: []ledgerPlanet{},
		Archives: ledgerArchives{
			Checked: ledgerArchiveCount(),
			Missing: ledgerMissingArchives(),
		},
	}
	overview.Research, overview.ResearchPlanets = ledgerResearchRows()

	info, statErr := os.Stat(overview.Path)
	if statErr == nil {
		overview.Exists = true
		overview.SizeBytes = info.Size()
		overview.UpdatedAt = info.ModTime().UTC().Format(time.RFC3339)
	}
	if wal, err := os.Stat(overview.Path + "-wal"); err == nil {
		overview.WALBytes = wal.Size()
		overview.SizeBytes += wal.Size()
	}

	expected := ledgerExpectedPlanets()
	sort.Strings(expected)
	seen := map[string]bool{}
	for _, planet := range expected {
		seen[planet] = true
		overview.Planets = append(overview.Planets, ledgerPlanet{Planet: planet})
	}

	if !overview.Exists {
		WriteResponse(w, overview)
		return
	}

	db, err := ledgerOpen()
	if err != nil {
		overview.Status = "error"
		overview.Summary = "The ledger database could not be opened."
		WriteResponse(w, overview)
		return
	}
	var schema string
	if err := db.QueryRow(`SELECT value FROM ledger_meta WHERE key='schema'`).Scan(&schema); err == nil {
		overview.Schema, _ = strconv.Atoi(schema)
	}

	rows, err := db.Query(`SELECT planet, planet_exists, space_exists, planet_clock, space_clock,
		revision, updated_at FROM ledger_planets`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var planet ledgerPlanet
			var planetExists, spaceExists int
			if err := rows.Scan(&planet.Planet, &planetExists, &spaceExists, &planet.PlanetClock,
				&planet.SpaceClock, &planet.Revision, &planet.UpdatedAt); err != nil {
				continue
			}
			planet.PlanetExists = planetExists != 0
			planet.SpaceExists = spaceExists != 0
			if !seen[planet.Planet] {
				seen[planet.Planet] = true
				overview.Planets = append(overview.Planets, planet)
			} else {
				for index := range overview.Planets {
					if overview.Planets[index].Planet == planet.Planet {
						overview.Planets[index] = planet
						break
					}
				}
			}
		}
	}

	sort.Slice(overview.Planets, func(i, j int) bool {
		return overview.Planets[i].Planet < overview.Planets[j].Planet
	})
	for index := range overview.Planets {
		planet := &overview.Planets[index]
		planet.CargoRows, planet.CargoUnits = ledgerTableCounts(db, planet.Planet, "cargo")
		planet.RequestRows, _ = ledgerTableCounts(db, planet.Planet, "requests")
		planet.LayoutRows, _ = ledgerTableCounts(db, planet.Planet, "layout")
		overview.CargoRows += planet.CargoRows
		overview.CargoUnits += planet.CargoUnits
		overview.ReqRows += planet.RequestRows
		overview.LayoutRows += planet.LayoutRows
	}

	WriteResponse(w, overview)
}

// ledgerTableCounts returns (rows, sum(count)) for a cargo table, or (rows, 0) for the
// request and layout tables, which do not have a count column.
func ledgerTableCounts(db *sql.DB, planet, suffix string) (int64, int64) {
	var rows int64
	if err := db.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM %s`, ledgerTable(planet, suffix))).Scan(&rows); err != nil {
		return 0, 0
	}
	if suffix != "cargo" {
		return rows, 0
	}
	var units int64
	if err := db.QueryRow(fmt.Sprintf(`SELECT COALESCE(SUM(count),0) FROM %s`, ledgerTable(planet, suffix))).Scan(&units); err != nil {
		return rows, 0
	}
	return rows, units
}
