package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/factorio"
	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// ImportProfileHandler creates a profile from an uploaded world, keeps the uploaded file
// as original_save.zip, converts it into the profile's live saves, and leaves that profile
// active. A conversion runs the manager's own Factorio, so the fleet must be stopped.
func ImportProfileHandler(w http.ResponseWriter, r *http.Request) {
	if id := firstRunningHosted(); id != "" {
		fail(w, http.StatusConflict, "%s is running; stop the fleet before importing a world", id)
		return
	}

	name, kind, raw, filename, err := readProfileUpload(r)
	if err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}
	if !profile.ValidName(name) {
		fail(w, http.StatusBadRequest, "the profile name is lowercase letters, digits, hyphens and underscores")
		return
	}
	if len(raw) == 0 {
		fail(w, http.StatusBadRequest, "the uploaded save is empty")
		return
	}
	if kind != profile.TypeSingle {
		kind = profile.TypeMulti
	}

	previous := activeProfile()
	paths, err := profile.Create(name, profileDefaultsOfKind(kind))
	if err != nil {
		fail(w, http.StatusConflict, "%s", err)
		return
	}

	var singleMods ModSet
	if kind == profile.TypeMulti {
		// A converted profile needs the mod set that world was made with, not an empty
		// default one. The active profile is the manager's current set.
		if previous.Dir != "" && previous.Dir != paths.Dir {
			if err := copyModSet(previous, paths); err != nil {
				log.Printf("profile import: could not copy the mod set: %v", err)
			}
		}
	} else {
		// A single-server world is not converted, but it still needs the mods its save
		// was made with. Copy only the archives the save names, and never the connector.
		header, err := saveHeaderFromBytes(raw)
		if err != nil {
			log.Printf("profile import: could not read the save's mod list: %v", err)
		} else {
			singleMods = copySaveMods(previous, paths, header.Mods)
		}
	}

	if err := profile.Activate(name); err != nil {
		fail(w, http.StatusInternalServerError, "%s", err)
		return
	}
	setCurrentProfile(paths)
	resetForProfile()
	ensureModSet()
	if kind == profile.TypeSingle && len(singleMods.Mods) > 0 {
		if err := saveModSet(singleMods); err != nil {
			log.Printf("profile import: could not write the single-server mod set: %v", err)
		}
	}

	if err := os.WriteFile(filepath.Join(paths.Dir, "original_save.zip"), raw, 0o644); err != nil {
		fail(w, http.StatusInternalServerError, "could not keep the uploaded save: %s", err)
		return
	}
	if meta, err := profile.LoadMeta(paths); err == nil {
		meta.ImportedFrom = filename
		meta.Type = kind
		_ = profile.SaveMeta(paths, meta)
	}

	if kind == profile.TypeSingle {
		// A single-server profile is one ordinary Factorio world. It is not cut into a
		// fleet, and the existing save is placed directly in the nauvis slot.
		if err := os.WriteFile(filepath.Join(paths.SavesDir, "nauvis.zip"), raw, 0o644); err != nil {
			fail(w, http.StatusInternalServerError, "could not write the single-server save: %s", err)
			return
		}
		log.Printf("profile: imported %s into %s as a single-server world", filename, name)
		WriteResponse(w, map[string]any{
			"profile": name,
			"type":    profile.TypeSingle,
			"save":    "nauvis.zip",
			"servers": map[string]string{"nauvis": "ok"},
		})
		return
	}

	saveName := strings.TrimSuffix(filepath.Base(filename), ".zip")
	if saveName == "" {
		saveName = name
	}

	fleetOperation()
	holdWatchdogFor(6 * time.Hour)
	defer holdWatchdogFor(watchdogQuiet)

	conversion.start(saveName, len(registry.Hosted()))
	result, err := convertSave(saveName, raw)
	conversion.finish(err)
	if err != nil {
		fail(w, http.StatusBadGateway, "%s", err)
		return
	}

	archive := filepath.Join(fleetSavesDir(), saveName+"_converted.zip")
	if err := extractConvertedSaves(archive, paths); err != nil {
		fail(w, http.StatusInternalServerError, "the converted saves were not written: %s", err)
		return
	}
	_ = os.MkdirAll(paths.MetaDir, 0o755)
	_ = os.WriteFile(filepath.Join(paths.MetaDir, "loaded"), []byte(saveName+"_converted"), 0o644)

	log.Printf("profile: imported %s into %s", filename, name)
	WriteResponse(w, map[string]any{
		"profile": name,
		"save":    saveName,
		"servers": result.Servers,
	})
}

// readProfileUpload takes the profile name, kind and the one save an import carries.
func readProfileUpload(r *http.Request) (string, string, []byte, string, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return "", "", nil, "", fmt.Errorf("cannot read the upload: %w", err)
	}

	name, filename, kind := "", "", profile.TypeMulti
	var raw []byte
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", nil, "", fmt.Errorf("cannot read the upload: %w", err)
		}

		switch part.FormName() {
		case "name":
			value, _ := io.ReadAll(io.LimitReader(part, 1024))
			name = strings.TrimSpace(string(value))
		case "type":
			value, _ := io.ReadAll(io.LimitReader(part, 100))
			if strings.TrimSpace(string(value)) == profile.TypeSingle {
				kind = profile.TypeSingle
			}
		case "savefile":
			filename = filepath.Base(part.FileName())
			raw, err = io.ReadAll(part)
			if err != nil {
				part.Close()
				return "", "", nil, "", fmt.Errorf("cannot read the uploaded save: %w", err)
			}
		}
		part.Close()
	}

	if name == "" {
		return "", "", nil, "", fmt.Errorf("a profile name is required")
	}
	if len(raw) == 0 {
		return "", "", nil, "", fmt.Errorf("no save file in the upload")
	}
	return name, kind, raw, filename, nil
}

// copyModSet copies the zips and the manager manifest from one profile to another. Packs
// are copied too: they are named copies of the same set and are useful immediately.
func copyModSet(from, to profile.Paths) error {
	if err := os.MkdirAll(to.ModsDir, 0o755); err != nil {
		return err
	}

	entries, err := os.ReadDir(from.ModsDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".zip") {
			continue
		}
		if err := copyFile(filepath.Join(from.ModsDir, entry.Name()), filepath.Join(to.ModsDir, entry.Name())); err != nil {
			return err
		}
	}

	for _, pair := range [][2]string{{from.Manifest, to.Manifest}, {from.Packs, to.Packs}} {
		if _, err := os.Stat(pair[0]); err != nil {
			continue
		}
		if err := copyFile(pair[0], pair[1]); err != nil {
			return err
		}
	}

	// These two are part of the mod install, not of the manager manifest: the game
	// settings and the enabled list. An imported world should start with the same ones.
	for _, name := range []string{"mod-list.json", "mod-settings.dat", "mod-settings.dat.bak"} {
		source := filepath.Join(from.ModsDir, name)
		if _, err := os.Stat(source); err != nil {
			continue
		}
		if err := copyFile(source, filepath.Join(to.ModsDir, name)); err != nil {
			return err
		}
	}
	return nil
}

// saveHeaderFromBytes reads level.dat out of an uploaded save. A single-server import
// needs the save's own mod list before the manager can decide what to copy; it does not
// need to start a game or convert the world to find that out.
func saveHeaderFromBytes(raw []byte) (factorio.SaveHeader, error) {
	var header factorio.SaveHeader

	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return header, fmt.Errorf("the save archive cannot be opened: %w", err)
	}

	var firstErr error
	for _, member := range []string{"level.dat", "level-init.dat"} {
		for _, file := range reader.File {
			if file.Name != member && !strings.HasSuffix(file.Name, "/"+member) {
				continue
			}
			handle, err := file.Open()
			if err != nil {
				firstErr = err
				continue
			}
			err = header.ReadHeader(handle)
			handle.Close()
			if err == nil {
				return header, nil
			}
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("the save has no level.dat")
	}
	return header, firstErr
}

// archiveVersion is the form a mod file is named with. Save headers carry four components,
// while mod zips are named with the three-component version; stripping a trailing zero from
// the fourth keeps flib 0.17.2.0 and flib_0.17.2.zip the same mod.
func archiveVersion(version factorio.Version) string {
	parts := strings.Split(version.String(), ".")
	for len(parts) > 3 && parts[len(parts)-1] == "0" {
		parts = parts[:len(parts)-1]
	}
	return strings.Join(parts, ".")
}

// copySaveMods copies the exact archives a save names from the active profile, except the
// fleet connector. It also writes a mod-list.json containing the built-in mods and the
// copies, so Factorio does not start with a fleet's list pointing at files this profile
// deliberately does not have.
func copySaveMods(from, to profile.Paths, required []factorio.Mod) ModSet {
	copied := ModSet{Mods: []FleetMod{}}
	if err := os.MkdirAll(to.ModsDir, 0o755); err != nil {
		log.Printf("profile import: could not make the single-server mods directory: %v", err)
		return copied
	}
	if from.Dir == "" || from.Dir == to.Dir {
		return copied
	}

	sourceSet := map[string]FleetMod{}
	for _, mod := range loadModSet().Mods {
		sourceSet[mod.Name] = mod
	}

	builtin := map[string]bool{
		"base": true, "space-age": true, "elevated-rails": true,
		"quality": true, "recycler": true,
	}
	seen := map[string]bool{}
	for _, mod := range required {
		name := mod.Name
		version := archiveVersion(mod.Version)
		if name == "" || builtin[name] || name == connectorMod || seen[name] {
			continue
		}
		seen[name] = true

		fleet, known := sourceSet[name]
		if !known {
			log.Printf("profile import: single-server save needs %s %s, but the active profile does not have it", name, version)
			continue
		}

		source := filepath.Join(from.ModsDir, fmt.Sprintf("%s_%s.zip", name, version))
		if _, err := os.Stat(source); err != nil {
			// The save may name a build the active set has since moved past. Prefer the
			// exact build and skip rather than putting a different version under its name.
			log.Printf("profile import: single-server save needs %s %s, which the active profile does not hold", name, version)
			continue
		}
		target := filepath.Join(to.ModsDir, filepath.Base(source))
		if err := copyFile(source, target); err != nil {
			log.Printf("profile import: could not copy %s: %v", filepath.Base(source), err)
			continue
		}

		fleet.Version = version
		fleet.Enabled = true
		copied.Mods = append(copied.Mods, fleet)
	}

	// A solo world keeps the connector for telemetry and speed control. It is not one of
	// the save's requirements, and copySaveMods deliberately excluded it from that loop.
	connector := sourceSet[connectorMod]
	// Prefer the manager's own copy: it is the one the manager keeps current, while an
	// active profile can still carry an older connector build.
	connectorSource := filepath.Join(statePath("mods"), fmt.Sprintf("%s_%s.zip", connectorMod, connectorVersion))
	if _, err := os.Stat(connectorSource); err != nil {
		connectorSource = filepath.Join(from.ModsDir, fmt.Sprintf("%s_%s.zip", connectorMod, connectorVersion))
	}
	if _, err := os.Stat(connectorSource); err == nil {
		if err := copyFile(connectorSource, filepath.Join(to.ModsDir, filepath.Base(connectorSource))); err != nil {
			log.Printf("profile import: could not add the solo connector: %v", err)
		} else {
			connector.Name = connectorMod
			connector.Version = connectorVersion
			connector.Enabled = true
			copied.Mods = append(copied.Mods, connector)
		}
	} else {
		log.Printf("profile import: the solo connector archive is missing")
	}

	entries := []struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
	}{
		{Name: "base", Enabled: true},
		{Name: "elevated-rails", Enabled: true},
		{Name: "quality", Enabled: true},
		{Name: "recycler", Enabled: true},
		{Name: "space-age", Enabled: true},
	}
	for _, mod := range copied.Mods {
		entries = append(entries, struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		}{Name: mod.Name, Enabled: true})
	}
	encoded, err := json.MarshalIndent(struct {
		Mods []struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		} `json:"mods"`
	}{Mods: entries}, "", "  ")
	if err == nil {
		if err := os.WriteFile(filepath.Join(to.ModsDir, "mod-list.json"), encoded, 0o644); err != nil {
			log.Printf("profile import: could not write the single-server mod list: %v", err)
		}
	}

	log.Printf("profile import: single-server world needs %d mods, copied %d", len(required), len(copied.Mods))
	return copied
}

func copyFile(source, target string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()

	output, err := os.Create(target)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		output.Close()
		return err
	}
	return output.Close()
}

// extractConvertedSaves puts each world in a converted archive into the profile's live
// saves, so the new profile starts without a separate load step.
func extractConvertedSaves(archivePath string, paths profile.Paths) error {
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer archive.Close()

	if err := os.MkdirAll(paths.SavesDir, 0o755); err != nil {
		return err
	}

	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() || !strings.HasSuffix(entry.Name, ".zip") {
			continue
		}

		source, err := entry.Open()
		if err != nil {
			return err
		}

		target := filepath.Join(paths.SavesDir, filepath.Base(entry.Name))
		partial := target + ".part"
		file, err := os.Create(partial)
		if err == nil {
			_, err = io.Copy(file, source)
			if err == nil {
				err = file.Sync()
			}
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
		}
		source.Close()
		if err == nil {
			err = os.Rename(partial, target)
		}
		if err != nil {
			_ = os.Remove(partial)
			return err
		}
	}
	return nil
}
