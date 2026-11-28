package api

import (
	"database/sql"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// Research levels, owned by the ledger.
//
// The tech tree is one tree in Space Age and one save per planet here, so every server has
// its own copy and they drift apart immediately. The fleet's answer is the *highest* level
// any planet has reached -- a level is work a planet really produced, so it cannot be taken
// away from it -- and this is where that answer lives, beside the cargo.
//
// Two inputs feed it, exactly like cargo:
//
//   - a finished research (and a level-up) arrives as an event and is applied at once;
//   - one technology per second arrives from each planet on a rotation, which is the heal
//     for a datagram that was dropped.
//
// Either way the ledger compares what the planet reported against what it holds, updates
// itself when the planet is ahead, and sends the higher value back when the planet is
// behind. Nothing polls for levels.
//
// What each planet is currently researching is recorded too, but only for the page: it is
// never written to another server, because a planet may research whatever it likes.

var researchMu sync.Mutex

// researchCache is the ledger's own copy of the levels, so a level report does not open a
// connection per datagram. It is filled on the first use and kept in step with the writes.
var researchCache map[string]int

// ledgerResearchLevel is the fleet's level for one technology.
type ledgerResearchLevel struct {
	Technology string `json:"technology"`
	Level      int    `json:"level"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

// ledgerResearchPlanet is what one planet is researching now.
type ledgerResearchPlanet struct {
	Planet    string `json:"planet"`
	Current   string `json:"current,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// researchLevel loads the fleet's levels, or the empty map when the ledger does not exist
// yet -- a fleet that has never had a ledger built has no levels to compare against.
func researchLevels() map[string]int {
	researchMu.Lock()
	defer researchMu.Unlock()

	if researchCache != nil {
		return researchCache
	}

	cache := map[string]int{}
	db, err := ledgerOpen()
	if err != nil {
		// No database yet. The caller treats an empty map as "nothing known", which is the
		// honest answer and is refilled by whatever the planets report.
		researchCache = cache
		return cache
	}

	rows, err := db.Query(`SELECT technology, level FROM ledger_research`)
	if err != nil {
		researchCache = cache
		return cache
	}
	defer rows.Close()
	for rows.Next() {
		var technology string
		var level int
		if err := rows.Scan(&technology, &level); err != nil {
			continue
		}
		cache[technology] = level
	}
	researchCache = cache
	return cache
}

// researchForget drops the in-memory copy. The next read reopens the database, which is what
// a profile switch and an archive load need: another world's levels are not this world's.
func researchForget() {
	researchMu.Lock()
	researchCache = nil
	researchMu.Unlock()
}

// ledgerApplyResearchLevel takes one planet's report and settles the fleet's answer.
//
// Three outcomes, and the middle one is the whole point of the rotation:
//
//   - the planet is ahead: the ledger records the new level and raises every other planet
//     that is behind it;
//   - the planet is behind: the ledger sends it the value the fleet already has, because this
//     is a datagram that was lost, not a planet that un-researched something;
//   - equal: nothing, which is the steady state.
func ledgerApplyResearchLevel(planet, technology string, level int, ready bool) {
	if planet == "" || technology == "" || level <= 0 {
		return
	}

	current := researchLevels()
	known := current[technology]

	if level <= known {
		if level < known {
			// A planet that reports less than the fleet holds has missed a push, not lost
			// the level: send it the higher value rather than lowering the fleet.
			raiseResearchOnPlanet(planet, technology, known)
		}
		return
	}

	if err := researchWriteLevel(technology, level); err != nil {
		ledgerLogError("research level "+technology, err)
		return
	}
	log.Printf("research: %s reached level %d on %s (was %d)", technology, level, planet, known)

	// The planet that reported it is already there; every other hosted planet is raised to
	// it, if it can take the write at all.
	raiseResearchEverywhere(planet, technology, level)
}

// researchWriteLevel records the fleet's level for one technology.
func researchWriteLevel(technology string, level int) error {
	db, err := ledgerOpen()
	if err != nil {
		return err
	}
	if _, err := db.Exec(`INSERT INTO ledger_research(technology, level, updated_at) VALUES(?,?,?)
		ON CONFLICT(technology) DO UPDATE SET level=excluded.level, updated_at=excluded.updated_at`,
		technology, level, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}

	researchMu.Lock()
	if researchCache != nil {
		researchCache[technology] = level
	}
	researchMu.Unlock()
	return nil
}

// raiseResearchEverywhere sends one technology's fleet level to every hosted planet except
// the one that reported it.
func raiseResearchEverywhere(origin, technology string, level int) {
	raiseResearchOnPlanets("", origin, technology, level)
}

// raiseResearchOnPlanet sends one technology's fleet level to a single planet.
func raiseResearchOnPlanet(planet, technology string, level int) {
	raiseResearchOnPlanets(planet, "", technology, level)
}

// raiseResearchOnPlanets is the single write path. `only` sends to one planet, `except`
// sends to all but one, and neither set means the whole fleet.
//
// The connector raises and never lowers, and it refuses a technology whose prerequisites are
// unmet, so a planet that cannot take the value simply stays where it is; the next rotation
// reports it again once it can.
func raiseResearchOnPlanets(only, except, technology string, level int) {
	if registry == nil {
		return
	}

	for _, node := range registry.Hosted() {
		if only != "" && node.ID != only {
			continue
		}
		if except != "" && node.ID == except {
			continue
		}
		if !isRunning(node.ID) {
			continue
		}

		payload := map[string]any{"levels": map[string]int{technology: level}}
		if err := registry.Post(node, "/research", payload, nil, nodes.WriteTimeout); err != nil {
			log.Printf("research: %s did not take %s=%d: %v", node.ID, technology, level, err)
		}
	}
}

// ledgerNoteResearchCurrent records what one planet is researching, for the page.
func ledgerNoteResearchCurrent(planet, current string) {
	if planet == "" {
		return
	}
	db, err := ledgerOpen()
	if err != nil {
		return
	}
	if _, err := db.Exec(`INSERT INTO ledger_research_planets(planet, current, updated_at) VALUES(?,?,?)
		ON CONFLICT(planet) DO UPDATE SET current=excluded.current, updated_at=excluded.updated_at`,
		planet, current, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		ledgerLogError("research current "+planet, err)
	}
}

// ledgerResearchRows is the page's read: the fleet's levels, and each planet's own current
// research.
func ledgerResearchRows() ([]ledgerResearchLevel, []ledgerResearchPlanet) {
	db, err := ledgerOpen()
	if err != nil {
		return nil, nil
	}

	levels := []ledgerResearchLevel{}
	if rows, err := db.Query(`SELECT technology, level, updated_at FROM ledger_research
		ORDER BY technology`); err == nil {
		defer rows.Close()
		for rows.Next() {
			var entry ledgerResearchLevel
			if err := rows.Scan(&entry.Technology, &entry.Level, &entry.UpdatedAt); err != nil {
				continue
			}
			levels = append(levels, entry)
		}
	}

	planets := []ledgerResearchPlanet{}
	if rows, err := db.Query(`SELECT planet, current, updated_at FROM ledger_research_planets
		ORDER BY planet`); err == nil {
		defer rows.Close()
		for rows.Next() {
			var entry ledgerResearchPlanet
			if err := rows.Scan(&entry.Planet, &entry.Current, &entry.UpdatedAt); err != nil {
				continue
			}
			planets = append(planets, entry)
		}
	}

	return levels, planets
}

// ledgerResearchSnapshot is the fleet's levels as a plain map, for a caller that has to
// send them somewhere (a custom instance's one-off copy).
func ledgerResearchSnapshot() map[string]int {
	levels := researchLevels()
	snapshot := make(map[string]int, len(levels))
	for technology, level := range levels {
		snapshot[technology] = level
	}
	return snapshot
}

// ledgerResearchCount is how many technologies the ledger holds a level for, for the summary.
func ledgerResearchCount(db *sql.DB) int64 {
	var rows int64
	if err := db.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM ledger_research`)).Scan(&rows); err != nil {
		return 0
	}
	return rows
}
