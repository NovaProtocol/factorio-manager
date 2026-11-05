package api

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/converter"
)

// MeasureFleetSaveHandler re-measures an archive that already exists.
//
// The numbers a conversion writes are taken while the world is still being put back together
// and on whatever speed the save was left at. Re-running the measurement loads each world on
// its own, at 1x, and writes back what it actually costs -- RAM, peak and UPS -- without
// touching the worlds themselves. Only metadata.json is replaced.
func MeasureFleetSaveHandler(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(filepath.Base(muxVar(r, "save")), ".zip")

	// The board, not a live call: auditing is the manager's own game over its own archive and
	// needs no node, so a node that is gone must not make this wait.
	if id := firstRunningHosted(); id != "" {
		fail(w, http.StatusConflict, "%s is running; stop the fleet before measuring", id)
		return
	}

	fleetOperation()
	holdWatchdogFor(6 * time.Hour)
	defer holdWatchdogFor(watchdogQuiet)

	conversion.startKind("measure", name, len(registry.Hosted()))
	measurements, err := processArchive(name, true)
	conversion.finish(err)
	if err != nil {
		fail(w, http.StatusBadGateway, "%s", err)
		return
	}

	log.Printf("measure: %s re-measured", name)
	WriteResponse(w, map[string]any{"measured": measurements})
}

// CleanFleetSaveHandler strips an archive that has already been converted.
//
// A world can grow a surface after the fact -- a mod added, something left switched on -- and
// a converted save is supposed to be one plain save per server: a planet, and nothing else,
// platforms included. This runs the same conversion over each of them again, so a stray
// surface is taken out without rebuilding the whole fleet from the original world.
func CleanFleetSaveHandler(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(filepath.Base(muxVar(r, "save")), ".zip")

	// The board, not a live call: cleaning is the manager's own game over its own archive and
	// needs no node, so a node that is gone must not make this wait.
	if id := firstRunningHosted(); id != "" {
		fail(w, http.StatusConflict, "%s is running; stop the fleet before cleaning", id)
		return
	}

	fleetOperation()
	holdWatchdogFor(6 * time.Hour)
	defer holdWatchdogFor(watchdogQuiet)

	conversion.startKind("clean", name, len(registry.Hosted()))
	measurements, err := processArchive(name, false)
	conversion.finish(err)
	if err != nil {
		fail(w, http.StatusBadGateway, "%s", err)
		return
	}

	log.Printf("clean: %s rewritten", name)
	WriteResponse(w, map[string]any{"cleaned": measurements})
}

// keepFor is what a server's save is allowed to hold. A planet keeps its own planet; the
// space server keeps no planet but owns the real platforms, which the converter names with
// the __platforms__ sentinel. Without it, a clean would strip the space world's own
// platforms and then fail its own verification.
func keepFor(id string) []string {
	if node, known := registry.Get(id); known {
		if node.Kind == "planet" {
			return []string{id}
		}
		if node.Kind == "space" {
			return []string{"__platforms__"}
		}
	}
	return []string{}
}

// processArchive loads every world in an archive in turn.
//
// Measured only, it takes their numbers and leaves them alone. Otherwise it converts each one
// down to its own planet -- which is how a converted save is cleaned, and how one that grew
// something it should not have gets put back -- and the archive is rewritten with what came
// out, beside the numbers taken from the worlds that will now load.
func processArchive(name string, measureOnly bool) (map[string]map[string]any, error) {
	path := filepath.Join(fleetSavesDir(), name+".zip")

	worlds, facts, order, err := readArchiveWorlds(path)
	if err != nil {
		return nil, err
	}
	if len(order) == 0 {
		return nil, fmt.Errorf("%s holds no worlds to measure", name)
	}

	modArchive, err := fleetModArchive()
	if err != nil {
		return nil, err
	}
	converterZip, err := os.ReadFile(converterZip())
	if err != nil {
		return nil, fmt.Errorf("the converter is not in the image: %w", err)
	}

	// The manager's own game, on the fleet's version; the first run after a version change
	// downloads it.
	conversion.step("preparing the manager's own Factorio")
	gameDir, err := managerFactorioDir()
	if err != nil {
		return nil, err
	}

	measurements := map[string]map[string]any{}
	for i, id := range order {
		if conversion.cancelled() {
			return nil, fmt.Errorf("cancelled")
		}

		label := "measuring"
		if !measureOnly {
			label = "cleaning"
		}

		conversion.at(id, "", label, i+1, 0, 0)
		conversion.step("%s %s at 1x", label, id)

		result, err := converter.Run(context.Background(), converter.Config{
			FactorioDir:  gameDir,
			WorkDir:      filepath.Join(statePath("converter")),
			Save:         worlds[id],
			SaveName:     id + ".zip",
			Keep:         keepFor(id),
			ModArchive:   modArchive,
			ConverterZip: converterZip,
			Measure:      measureOnly,
			Progress:     func(format string, args ...any) { conversion.step(format, args...) },
			Cancelled:    conversion.cancelled,
		})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}

		// Cleaned: what came out of the conversion is what this server holds now. Measured
		// only: the world is left exactly as it was.
		if !measureOnly && len(result.Save) > 0 {
			worlds[id] = result.Save
			conversion.step("%s: rewritten, %d bytes", id, len(result.Save))
		}

		measurements[id] = map[string]any{
			"rss_mib": result.RSSMiB, "peak_mib": result.PeakMiB, "ups": result.UPS,
		}
		conversion.step("%s: %.0f MiB, %.0f UPS", id, result.RSSMiB, result.UPS)
	}

	if err := writeArchiveSaves(path, worlds, order, facts, measurements); err != nil {
		return nil, err
	}
	return measurements, nil
}

// readArchiveWorlds opens an archive and hands back its worlds, its facts, and the order the
// worlds are measured in. metadata.json is deliberately dropped: it is what is being rebuilt.
func readArchiveWorlds(path string) (map[string][]byte, []byte, []string, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("no save called %q: %w", filepath.Base(path), err)
	}
	defer archive.Close()

	worlds := map[string][]byte{}
	var facts []byte
	var order []string

	for _, file := range archive.File {
		switch {
		case file.Name == "metadata.json":
			continue
		case file.Name == "fleet.json":
			handle, err := file.Open()
			if err != nil {
				return nil, nil, nil, err
			}
			facts, err = io.ReadAll(handle)
			handle.Close()
			if err != nil {
				return nil, nil, nil, err
			}
		default:
			handle, err := file.Open()
			if err != nil {
				return nil, nil, nil, err
			}
			raw, err := io.ReadAll(handle)
			handle.Close()
			if err != nil {
				return nil, nil, nil, err
			}
			id := strings.TrimSuffix(filepath.Base(file.Name), ".zip")
			worlds[id] = raw
			order = append(order, id)
		}
	}

	sort.Strings(order)
	return worlds, facts, order, nil
}

// writeArchiveSaves puts the same worlds back with a fresh metadata.json, in place. It is
// written beside the original and moved over it, so a failure part way through leaves the
// archive that was there.
func writeArchiveSaves(path string, worlds map[string][]byte, order []string, facts []byte, measurements map[string]map[string]any) error {
	temp := path + ".measuring"

	file, err := os.Create(temp)
	if err != nil {
		return err
	}

	archive := zip.NewWriter(file)
	fail := func(err error) error {
		archive.Close()
		file.Close()
		os.Remove(temp)
		return err
	}

	for _, id := range order {
		header := &zip.FileHeader{Name: id + ".zip", Method: zip.Deflate, Modified: time.Now()}
		entry, err := archive.CreateHeader(header)
		if err != nil {
			return fail(err)
		}
		if _, err := entry.Write(worlds[id]); err != nil {
			return fail(err)
		}
	}

	if len(facts) > 0 {
		entry, err := archive.Create("fleet.json")
		if err != nil {
			return fail(err)
		}
		if _, err := entry.Write(facts); err != nil {
			return fail(err)
		}
	}

	total := 0.0
	for _, measured := range measurements {
		if rss, ok := measured["rss_mib"].(float64); ok {
			total += rss
		}
	}

	metadata := map[string]any{
		"created_at":             time.Now().UTC(),
		"planets":                measurements,
		"total_expected_ram_mib": total,
	}
	if speeds := speedsFor(measurements); len(speeds) > 0 {
		metadata["speeds"] = speeds
	}

	encoded, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return fail(err)
	}
	entry, err := archive.Create("metadata.json")
	if err != nil {
		return fail(err)
	}
	if _, err := entry.Write(encoded); err != nil {
		return fail(err)
	}

	if err := archive.Close(); err != nil {
		file.Close()
		os.Remove(temp)
		return err
	}
	if err := file.Close(); err != nil {
		os.Remove(temp)
		return err
	}

	return os.Rename(temp, path)
}
