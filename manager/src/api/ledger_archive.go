package api

import (
	"archive/zip"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// ledgerArchiveEntry is the small manifest beside ledger.db in a fleet archive.
type ledgerArchiveEntry struct {
	Version   int      `json:"version"`
	Schema    int      `json:"schema"`
	CreatedAt string   `json:"created_at"`
	Checksum  string   `json:"sha256"`
	Planets   []string `json:"planets"`
	CargoRows int      `json:"cargo_rows"`
	ReqRows   int      `json:"request_rows"`
}

func ledgerExpectedPlanets() []string {
	out := []string{}
	if registry == nil {
		return out
	}
	for _, node := range registry.Hosted() {
		if node.Kind == "planet" {
			out = append(out, node.ID)
		}
	}
	return out
}

func ledgerFileChecksum(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func ledgerArchiveManifest(path string) (*ledgerArchiveEntry, error) {
	checksum, err := ledgerFileChecksum(path)
	if err != nil {
		return nil, err
	}
	manifest := &ledgerArchiveEntry{
		Version:   1,
		Schema:    ledgerSchema,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Checksum:  checksum,
		Planets:   ledgerExpectedPlanets(),
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	for _, planet := range manifest.Planets {
		var cargo, requests int64
		_ = db.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s", ledgerTable(planet, "cargo"))).Scan(&cargo)
		_ = db.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s", ledgerTable(planet, "requests"))).Scan(&requests)
		manifest.CargoRows += int(cargo)
		manifest.ReqRows += int(requests)
	}
	return manifest, nil
}

func ledgerCheckDBFile(path string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("ledger database is missing: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()

	var integrity string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return fmt.Errorf("ledger integrity check failed: %w", err)
	}
	if integrity != "ok" {
		return fmt.Errorf("ledger integrity check: %s", integrity)
	}

	var schema string
	if err := db.QueryRow(`SELECT value FROM ledger_meta WHERE key='schema'`).Scan(&schema); err != nil {
		return fmt.Errorf("ledger metadata is missing: %w", err)
	}
	if schema != fmt.Sprint(ledgerSchema) {
		return fmt.Errorf("ledger schema is %s, expected %d", schema, ledgerSchema)
	}

	planets := ledgerExpectedPlanets()
	for _, planet := range planets {
		var exists int
		if err := db.QueryRow(`SELECT 1 FROM ledger_planets WHERE planet=?`, planet).Scan(&exists); err != nil {
			return fmt.Errorf("%s has no ledger row: %w", planet, err)
		}
		for _, suffix := range []string{"cargo", "requests", "layout"} {
			var name string
			query := `SELECT name FROM sqlite_master WHERE type='table' AND name=?`
			if err := db.QueryRow(query, ledgerTable(planet, suffix)).Scan(&name); err != nil {
				return fmt.Errorf("%s has no %s table: %w", planet, suffix, err)
			}
		}
	}
	return nil
}

func preflightFleetSave(archive *zip.Reader, name string) error {
	entries := map[string]*zip.File{}
	for _, entry := range archive.File {
		entries[entry.Name] = entry
	}
	if _, ok := entries["fleet.json"]; !ok {
		return fmt.Errorf("%s has no fleet.json", name)
	}

	if registry == nil {
		return fmt.Errorf("no fleet registry")
	}
	for _, node := range registry.Hosted() {
		entry, ok := entries[node.ID+".zip"]
		if !ok || entry == nil {
			return fmt.Errorf("%s has no save for %s", name, node.ID)
		}
	}

	ledger, ok := entries["ledger.db"]
	if !ok || ledger == nil {
		return fmt.Errorf("missing ledger data: %s", name)
	}
	if _, ok := entries["ledger.json"]; !ok {
		return fmt.Errorf("missing ledger manifest: %s", name)
	}

	temp, err := os.CreateTemp("", "fms-ledger-check-*.db")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	reader, err := ledger.Open()
	if err != nil {
		temp.Close()
		return err
	}
	_, copyErr := io.Copy(temp, reader)
	reader.Close()
	closeErr := temp.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ledgerCheckDBFile(tempPath); err != nil {
		return fmt.Errorf("ledger data is invalid: %w", err)
	}
	return nil
}

func restoreLedgerEntry(archive *zip.Reader, name string) error {
	var entry *zip.File
	for _, candidate := range archive.File {
		if candidate.Name == "ledger.db" {
			entry = candidate
			break
		}
	}
	if entry == nil {
		return fmt.Errorf("missing ledger data: %s", name)
	}
	reader, err := entry.Open()
	if err != nil {
		return err
	}
	defer reader.Close()

	ledgerClose()
	target := ledgerPath()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	partial := target + ".part"
	file, err := os.Create(partial)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, reader)
	syncErr := file.Sync()
	closeErr := file.Close()
	if copyErr != nil {
		os.Remove(partial)
		return copyErr
	}
	if syncErr != nil {
		os.Remove(partial)
		return syncErr
	}
	if closeErr != nil {
		os.Remove(partial)
		return closeErr
	}
	if err := ledgerCheckDBFile(partial); err != nil {
		os.Remove(partial)
		return err
	}
	if err := os.Rename(partial, target); err != nil {
		os.Remove(partial)
		return err
	}
	_ = os.Remove(target + "-wal")
	_ = os.Remove(target + "-shm")
	ledgerReset()
	// The archive carries its own research levels, so a rewind restores them with the cargo
	// rather than leaving the fleet on levels from the world that was just replaced.
	researchForget()
	return nil
}

func ledgerManifestJSON(manifest *ledgerArchiveEntry) ([]byte, error) {
	return json.MarshalIndent(manifest, "", "  ")
}
