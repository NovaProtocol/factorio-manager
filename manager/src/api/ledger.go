package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The connector ledger.
//
// One SQLite database per profile. It is the manager's durable canonical picture of
// every connector hub: requests, layout and absolute cargo counts, with quality in
// every key. It is not a copy of every space platform; only the connector hubs are
// tracked.
//
// The database is also the snapshot that travels inside a fleet save. Loading an
// older archive restores its ledger, so a rewind cannot keep future cargo counts.

const ledgerSchema = 1

var (
	ledgerMu sync.Mutex
	ledgerDB *sql.DB
	ledgerAt string
)

func ledgerPath() string { return profileMetaPath("ledger.db") }

func ledgerSafe(name string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			out.WriteRune(r)
		} else {
			out.WriteByte('_')
		}
	}
	if out.Len() == 0 {
		return "unknown"
	}
	return out.String()
}

func ledgerTable(planet, suffix string) string {
	return "ledger_" + ledgerSafe(planet) + "_" + suffix
}

func ledgerOpen() (*sql.DB, error) {
	ledgerMu.Lock()
	defer ledgerMu.Unlock()

	path := ledgerPath()
	if ledgerDB != nil && ledgerAt == path {
		return ledgerDB, nil
	}
	if ledgerDB != nil {
		_ = ledgerDB.Close()
		ledgerDB = nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout = 5000"); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec("PRAGMA journal_mode = WAL"); err != nil {
		db.Close()
		return nil, err
	}
	if err := ledgerMigrate(db); err != nil {
		db.Close()
		return nil, err
	}
	ledgerDB = db
	ledgerAt = path
	return db, nil
}

func ledgerMigrate(db *sql.DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS ledger_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS ledger_planets (
			planet TEXT PRIMARY KEY,
			planet_exists INTEGER NOT NULL DEFAULT 0,
			space_exists INTEGER NOT NULL DEFAULT 0,
			planet_clock INTEGER NOT NULL DEFAULT 0,
			space_clock INTEGER NOT NULL DEFAULT 0,
			revision INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ledger_events (
			event_id TEXT PRIMARY KEY,
			planet TEXT NOT NULL,
			side TEXT NOT NULL,
			kind TEXT NOT NULL,
			payload TEXT NOT NULL,
			revision INTEGER NOT NULL,
			applied_at TEXT NOT NULL
		)`,
		// The fleet's research levels. One row per level-based technology, holding the
		// highest level any planet has reached: a level is work a planet really produced,
		// so it is the one thing the fleet keeps rather than re-derives. Nothing here is
		// keyed by planet -- the value is the fleet's, and who contributed it is not kept.
		`CREATE TABLE IF NOT EXISTS ledger_research (
			technology TEXT PRIMARY KEY,
			level INTEGER NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		// What each planet is researching right now. This is that planet's own business
		// and it is never written to another server; the page shows it so an operator can
		// see the fleet's spread at a glance.
		`CREATE TABLE IF NOT EXISTS ledger_research_planets (
			planet TEXT PRIMARY KEY,
			current TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL
		)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return err
		}
	}
	_, err := db.Exec(`INSERT INTO ledger_meta(key,value) VALUES('schema',?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, fmt.Sprint(ledgerSchema))
	return err
}

func ledgerEnsurePlanet(db *sql.DB, planet string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.Exec(`INSERT INTO ledger_planets(planet,updated_at) VALUES(?,?)
		ON CONFLICT(planet) DO NOTHING`, planet, now); err != nil {
		return err
	}
	statements := []string{
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			side TEXT NOT NULL,
			item TEXT NOT NULL,
			quality TEXT NOT NULL,
			count INTEGER NOT NULL,
			revision INTEGER NOT NULL,
			source TEXT NOT NULL,
			event_id TEXT,
			updated_at TEXT NOT NULL,
			PRIMARY KEY(side,item,quality)
		)`, ledgerTable(planet, "cargo")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			side TEXT NOT NULL,
			section TEXT NOT NULL,
			item TEXT NOT NULL,
			quality TEXT NOT NULL,
			count INTEGER NOT NULL,
			max_count INTEGER NOT NULL DEFAULT 0,
			request_from TEXT,
			import_from TEXT,
			minimum_delivery_count INTEGER,
			revision INTEGER NOT NULL,
			event_id TEXT,
			updated_at TEXT NOT NULL,
			PRIMARY KEY(side,section,item,quality)
		)`, ledgerTable(planet, "requests")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			side TEXT PRIMARY KEY,
			bays INTEGER,
			layout TEXT,
			bay_seq INTEGER NOT NULL DEFAULT 0,
			revision INTEGER NOT NULL,
			updated_at TEXT NOT NULL
		)`, ledgerTable(planet, "layout")),
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}

func ledgerNextRevision(db *sql.DB, planet string) (int64, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	revision, err := ledgerNextRevisionTx(tx, planet)
	if err != nil {
		return 0, err
	}
	return revision, tx.Commit()
}

func ledgerNextRevisionTx(tx *sql.Tx, planet string) (int64, error) {
	var revision int64
	if err := tx.QueryRow(`SELECT revision FROM ledger_planets WHERE planet=?`, planet).Scan(&revision); err != nil {
		return 0, err
	}
	revision++
	if _, err := tx.Exec(`UPDATE ledger_planets SET revision=?, updated_at=? WHERE planet=?`,
		revision, time.Now().UTC().Format(time.RFC3339Nano), planet); err != nil {
		return 0, err
	}
	return revision, nil
}

func ledgerApplyState(state connectorState) error {
	if state.Planet == "" || (state.Role != "planet" && state.Role != "space") {
		return nil
	}
	db, err := ledgerOpen()
	if err != nil {
		return err
	}
	if err := ledgerEnsurePlanet(db, state.Planet); err != nil {
		return err
	}
	revision, err := ledgerNextRevision(db, state.Planet)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	exists := 0
	if state.Exists {
		exists = 1
	}
	column := state.Role + "_exists"
	clock := state.Role + "_clock"
	if _, err := tx.Exec(fmt.Sprintf(`UPDATE ledger_planets SET %s=?, %s=? WHERE planet=?`, column, clock),
		exists, state.Clock, state.Planet); err != nil {
		return err
	}

	cargo := ledgerTable(state.Planet, "cargo")
	if state.HasCargo {
		if _, err := tx.Exec(fmt.Sprintf(`DELETE FROM %s WHERE side=?`, cargo), state.Role); err != nil {
			return err
		}
		// A hub has one row per item/quality, but an inventory read can return several
		// stacks of the same item. Aggregate before writing, or the ledger's primary key
		// rejects the second stack during a rebuild.
		totals := map[string]platformItem{}
		for _, item := range state.Cargo {
			if item.Item == "" || item.Count <= 0 {
				continue
			}
			key := item.Item + "\x00" + ledgerQuality(item.Quality)
			entry := totals[key]
			entry.Item = item.Item
			entry.Quality = item.Quality
			entry.Count += item.Count
			totals[key] = entry
		}
		for _, item := range totals {
			if _, err := tx.Exec(fmt.Sprintf(`INSERT INTO %s
			(side,item,quality,count,revision,source,event_id,updated_at)
			VALUES(?,?,?,?,?,?,?,?)`, cargo),
				state.Role, item.Item, ledgerQuality(item.Quality), item.Count, revision, "state", "", now); err != nil {
				return err
			}
		}
	}

	requests := ledgerTable(state.Planet, "requests")
	if state.HasRequests {
		if _, err := tx.Exec(fmt.Sprintf(`DELETE FROM %s WHERE side=?`, requests), state.Role); err != nil {
			return err
		}
		sections := []struct {
			name string
			list platformRequestList
		}{
			{"incoming", state.Incoming},
			{"outgoing", state.Outgoing},
			{"buffer", state.Buffer},
		}
		for _, section := range sections {
			totals := map[string]platformRequest{}
			for _, entry := range section.list {
				if entry.Item == "" || entry.Count <= 0 {
					continue
				}
				key := entry.Item + "\x00" + ledgerQuality(entry.Quality)
				merged := totals[key]
				merged.Item = entry.Item
				merged.Quality = entry.Quality
				merged.Count += entry.Count
				merged.MaxCount += entry.MaxCount
				if merged.RequestFrom == "" {
					merged.RequestFrom = entry.RequestFrom
				}
				if merged.ImportFrom == "" {
					merged.ImportFrom = entry.ImportFrom
				}
				if merged.MinimumDeliveryCount == nil {
					merged.MinimumDeliveryCount = entry.MinimumDeliveryCount
				}
				totals[key] = merged
			}
			for _, entry := range totals {
				if _, err := tx.Exec(fmt.Sprintf(`INSERT INTO %s
				(side,section,item,quality,count,max_count,request_from,import_from,
				 minimum_delivery_count,revision,event_id,updated_at)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, requests),
					state.Role, section.name, entry.Item, ledgerQuality(entry.Quality), entry.Count,
					entry.MaxCount, entry.RequestFrom, entry.ImportFrom, entry.MinimumDeliveryCount,
					revision, "", now); err != nil {
					return err
				}
			}
		}
	}

	layout := ledgerTable(state.Planet, "layout")
	if state.Bays != nil || state.Layout != "" {
		if _, err := tx.Exec(fmt.Sprintf(`INSERT INTO %s(side,bays,layout,bay_seq,revision,updated_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(side) DO UPDATE SET bays=excluded.bays,layout=excluded.layout,
		bay_seq=excluded.bay_seq,revision=excluded.revision,updated_at=excluded.updated_at`, layout),
			state.Role, state.Bays, state.Layout, state.BaySeq, revision, now); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func ledgerQuality(quality string) string {
	if quality == "" {
		return "normal"
	}
	return quality
}

// ledgerApplyPod records the event once, then moves the source side's canonical count by
// the delta. The event id is the idempotency key; replaying a pod is harmless.
func ledgerApplyPod(id, planet, role, direction string, cargo platformItemList) error {
	if id == "" || planet == "" || (role != "planet" && role != "space") {
		return nil
	}
	db, err := ledgerOpen()
	if err != nil {
		return err
	}
	if err := ledgerEnsurePlanet(db, planet); err != nil {
		return err
	}
	body, _ := json.Marshal(cargo)
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM ledger_events WHERE event_id=?`, id).Scan(&exists); err == nil {
		return tx.Commit()
	}
	revision, err := ledgerNextRevisionTx(tx, planet)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO ledger_events
		(event_id,planet,side,kind,payload,revision,applied_at) VALUES(?,?,?,?,?,?,?)`,
		id, planet, role, "pod", string(body), revision, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}

	sign := int64(1)
	if direction == "remove" {
		sign = -1
	}
	table := ledgerTable(planet, "cargo")
	now := time.Now().UTC().Format(time.RFC3339Nano)
	// A pod delta belongs to the side that emitted it, and to that side alone.
	//
	// It used to be applied to BOTH sides, and that is the root of the over-supply: a delta
	// and an absolute write disagree about what they describe. The delta only moves the row it
	// came from; the counterpart's row is written by the mirror's own measurement of that hub,
	// and by the reconcile when the two must be brought level. Applying one hub's change to the
	// other's row as well made the pair drift with every pod, which is what grew without bound
	// until the runaway guard caught it and stopped the fleet.
	for _, side := range []string{role} {
		for _, item := range cargo {
			if item.Item == "" || item.Count <= 0 {
				continue
			}
			if _, err := tx.Exec(fmt.Sprintf(`INSERT INTO %s
				(side,item,quality,count,revision,source,event_id,updated_at)
				VALUES(?,?,?,?,?,?,?,?)
				ON CONFLICT(side,item,quality) DO UPDATE SET
					count=MAX(0, %s.count + CAST(excluded.count AS INTEGER)),
					revision=excluded.revision, source=excluded.source,
					event_id=excluded.event_id, updated_at=excluded.updated_at`, table, table),
				side, item.Item, ledgerQuality(item.Quality), sign*item.Count, revision, "pod", id, now); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func ledgerSetItem(planet, side, item, quality string, count int64, source string) error {
	if planet == "" || item == "" {
		return nil
	}
	db, err := ledgerOpen()
	if err != nil {
		return err
	}
	if err := ledgerEnsurePlanet(db, planet); err != nil {
		return err
	}
	revision, err := ledgerNextRevision(db, planet)
	if err != nil {
		return err
	}
	table := ledgerTable(planet, "cargo")
	_, err = db.Exec(fmt.Sprintf(`INSERT INTO %s
		(side,item,quality,count,revision,source,event_id,updated_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(side,item,quality) DO UPDATE SET
			count=excluded.count,revision=excluded.revision,source=excluded.source,
			event_id=excluded.event_id,updated_at=excluded.updated_at`, table),
		side, item, ledgerQuality(quality), count, revision, source, "", time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

type ledgerItem struct {
	Item    string `json:"item"`
	Quality string `json:"quality"`
	Count   int64  `json:"count"`
}

func ledgerManifest(planet, side string) ([]ledgerItem, error) {
	db, err := ledgerOpen()
	if err != nil {
		return nil, err
	}
	if err := ledgerEnsurePlanet(db, planet); err != nil {
		return nil, err
	}
	table := ledgerTable(planet, "cargo")
	rows, err := db.Query(fmt.Sprintf(`SELECT item,quality,count FROM %s WHERE side=? ORDER BY item,quality`, table), side)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ledgerItem
	for rows.Next() {
		var item ledgerItem
		if err := rows.Scan(&item.Item, &item.Quality, &item.Count); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func ledgerTotal(planet, side string) (int64, error) {
	items, err := ledgerManifest(planet, side)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, item := range items {
		total += item.Count
	}
	return total, nil
}

// ledgerRecordCargo writes a whole hub's cargo into the ledger as the canonical count for
// that side. It is what keeps the ledger's row and the hub it describes from disagreeing
// after something other than a pod has rewritten the hub.
func ledgerRecordCargo(side, planet string, cargo platformItemList) {
	if planet == "" || (side != "planet" && side != "space") {
		return
	}
	// Aggregate first: a hub can hold several stacks of one item, and the primary key is
	// (side, item, quality), so writing them one at a time would reject the second.
	totals := map[string]platformItem{}
	for _, entry := range cargo {
		if entry.Item == "" || entry.Count <= 0 {
			continue
		}
		key := entry.Item + "\x00" + ledgerQuality(entry.Quality)
		merged := totals[key]
		merged.Item = entry.Item
		merged.Quality = entry.Quality
		merged.Count += entry.Count
		totals[key] = merged
	}

	for _, entry := range totals {
		if err := ledgerSetItem(planet, side, entry.Item, entry.Quality, entry.Count, "sync"); err != nil {
			ledgerLogError("record cargo "+planet+" "+entry.Item, err)
		}
	}
}

// ledgerRecordCargoItem writes one item's canonical count for one side. It is how a drifted
// row heals without touching the hub: the probe says what the hub holds, the planet side
// says what it should hold, and the row records the answer.
func ledgerRecordCargoItem(side, planet, item, quality string, count int64) {
	if planet == "" || item == "" || (side != "planet" && side != "space") {
		return
	}
	if err := ledgerSetItem(planet, side, item, quality, count, "sync"); err != nil {
		ledgerLogError("record cargo "+planet+" "+item, err)
	}
}

// ledgerCargoRow reads one item's canonical count for a side, and whether the ledger actually
// holds that row. The second half matters: an item the ledger has never recorded has no
// authority to enforce, and treating "no row" as "should hold 0" is what emptied a hub.
func ledgerCargoRow(planet, side, item, quality string) (int64, bool) {
	db, err := ledgerOpen()
	if err != nil {
		return 0, false
	}
	var count int64
	var updated string
	err = db.QueryRow(fmt.Sprintf(`SELECT count, updated_at FROM %s WHERE side=? AND item=? AND quality=?`,
		ledgerTable(planet, "cargo")), side, item, ledgerQuality(quality)).Scan(&count, &updated)
	if err != nil || updated == "" {
		return 0, false
	}
	return count, true
}

// ledgerItemRequest is the item's requested count on that side, which is the limit a hub is
// measured against. Absent means the ledger has no request for it, so there is no limit.
func ledgerItemRequest(planet, side, item, quality string) (int64, bool) {
	db, err := ledgerOpen()
	if err != nil {
		return 0, false
	}
	var request int64
	err = db.QueryRow(fmt.Sprintf(`SELECT COALESCE(SUM(max_count),0) FROM %s WHERE side=? AND item=? AND quality=?`,
		ledgerTable(planet, "requests")), side, item, ledgerQuality(quality)).Scan(&request)
	if err != nil {
		return 0, false
	}
	return request, true
}

// ledgerBuildCargoFromLeast writes a planet's cargo from the side that has the least of each
// item.
//
// This is the only moment a hub is a source: while the ledger does not exist yet. A side that
// has shipped some away is the honest reading, and the side holding a surplus is the drifted
// one, so the least of the two is what a fresh ledger starts from. Once it is written the
// ledger is the authority and both hubs are corrected to it.
func ledgerBuildCargoFromLeast(planet string, planetCargo, spaceCargo platformItemList) {
	least := map[string]platformItem{}
	collect := func(list platformItemList) {
		for _, entry := range list {
			if entry.Item == "" || entry.Count < 0 {
				continue
			}
			key := entry.Item + "\x00" + ledgerQuality(entry.Quality)
			if current, seen := least[key]; !seen || entry.Count < current.Count {
				least[key] = platformItem{Item: entry.Item, Quality: entry.Quality, Count: entry.Count}
			}
		}
	}
	collect(planetCargo)
	collect(spaceCargo)

	for _, entry := range least {
		for _, side := range []string{"planet", "space"} {
			if err := ledgerSetItem(planet, side, entry.Item, entry.Quality, entry.Count, "build"); err != nil {
				ledgerLogError("build cargo "+planet+" "+entry.Item, err)
			}
		}
	}
	ledgerLogf("BUILT: %s cargo from the least side, %d item(s). Action: ledger is now the authority", planet, len(least))
}

func ledgerItemCount(planet, side, item, quality string) (int64, bool) {
	db, err := ledgerOpen()
	if err != nil {
		return 0, false
	}
	if err := ledgerEnsurePlanet(db, planet); err != nil {
		return 0, false
	}
	var count int64
	err = db.QueryRow(fmt.Sprintf(`SELECT count FROM %s WHERE side=? AND item=? AND quality=?`,
		ledgerTable(planet, "cargo")), side, item, ledgerQuality(quality)).Scan(&count)
	if err != nil {
		return 0, false
	}
	return count, true
}

func ledgerRevision(planet string) int64 {
	db, err := ledgerOpen()
	if err != nil {
		return 0
	}
	var revision int64
	_ = db.QueryRow(`SELECT revision FROM ledger_planets WHERE planet=?`, planet).Scan(&revision)
	return revision
}

func ledgerSnapshot(path string) error {
	db, err := ledgerOpen()
	if err != nil {
		return err
	}
	if _, err := db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return err
	}
	_ = os.Remove(path)
	quoted := strings.ReplaceAll(path, "'", "''")
	_, err = db.Exec("VACUUM INTO '" + quoted + "'")
	return err
}

// ledgerCheckpoint folds the WAL into the main database file. A rebuild otherwise leaves
// almost all of its data in ledger.db-wal: the file itself can look empty even though the
// ledger is complete. The archive path checkpoints through ledgerSnapshot; this is for the
// live ledger page and for the rebuild's own end state.
func ledgerCheckpoint() error {
	db, err := ledgerOpen()
	if err != nil {
		return err
	}
	_, err = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

func ledgerClose() {
	ledgerMu.Lock()
	defer ledgerMu.Unlock()
	if ledgerDB != nil {
		_ = ledgerDB.Close()
		ledgerDB = nil
		ledgerAt = ""
	}
}

// ledgerReset is called when the active profile changes. The next access opens the new
// profile's database; nothing from the old world may be carried across.
func ledgerReset() {
	ledgerClose()
}

func ledgerLogError(what string, err error) {
	if err != nil {
		log.Printf("ledger: %s: %v", what, err)
	}
}
