package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/converter"
	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// A new Multi Server world starts as one generated save and goes through the same
// conversion as an imported world. The converter pre-generates every Space Age planet
// surface before it cuts the save apart, so a new world can be created without a
// hand-made save and without every planet having been visited first.

const convertedSuffix = "_converted"

// CreateWorldProfileHandler creates a profile with a generated world. A Single Server
// profile keeps the existing lazy `--create` start path; a Multi Server profile generates
// a source save, converts it, and leaves the new profile active.
func CreateWorldProfileHandler(w http.ResponseWriter, r *http.Request) {
	if id := firstRunningHosted(); id != "" {
		fail(w, http.StatusConflict, "%s is running; stop the fleet before creating a world", id)
		return
	}

	var body struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}
	if !profile.ValidName(body.Name) {
		fail(w, http.StatusBadRequest, "a profile name is lowercase letters, digits, hyphens and underscores, up to 63 characters")
		return
	}

	previous := activeProfile()
	if body.Type == profile.TypeSingle {
		paths, err := createActiveProfile(body.Name, profile.TypeSingle, previous)
		if err != nil {
			fail(w, http.StatusConflict, "%s", err)
			return
		}
		WriteResponse(w, map[string]any{
			"profile":   paths.Name,
			"type":      profile.TypeSingle,
			"generated": false,
			"detail":    "the Solo server will generate the save on its first start",
		})
		return
	}

	target, err := createActiveProfile(body.Name, profile.TypeMulti, previous)
	if err != nil {
		fail(w, http.StatusConflict, "%s", err)
		return
	}

	raw, err := generateMultiSource(target)
	if err != nil {
		abandonProfile(target, previous)
		fail(w, http.StatusBadGateway, "the new world could not be generated: %s", err)
		return
	}
	if err := os.WriteFile(filepath.Join(target.Dir, "original_save.zip"), raw, 0o644); err != nil {
		abandonProfile(target, previous)
		fail(w, http.StatusInternalServerError, "the generated save could not be kept: %s", err)
		return
	}

	result, err := convertActiveProfile(target, raw, target.Name+"-source")
	if err != nil {
		abandonProfile(target, previous)
		fail(w, http.StatusBadGateway, "the new world could not be converted: %s", err)
		return
	}

	WriteResponse(w, map[string]any{
		"profile":   target.Name,
		"type":      profile.TypeMulti,
		"generated": true,
		"servers":   result.Servers,
	})
}

// ConvertProfileHandler turns the active Single Server profile into a new Multi Server
// profile. The source profile is left untouched; the new profile is named
// <source>_converted, then _converted1, _converted2, ...
func ConvertProfileHandler(w http.ResponseWriter, r *http.Request) {
	name := muxVar(r, "profile")
	source := profile.PathsFor(name)
	if meta, metaErr := profile.LoadMeta(source); metaErr != nil {
		fail(w, http.StatusNotFound, "no profile called %q", name)
		return
	} else if meta.Kind() != profile.TypeSingle {
		fail(w, http.StatusBadRequest, "%s is not a Single Server profile", name)
		return
	}
	if !hasActiveProfile() || activeProfile().Name != name {
		fail(w, http.StatusConflict, "open %s before converting it", name)
		return
	}
	if id := firstRunningHosted(); id != "" {
		fail(w, http.StatusConflict, "%s is running; stop it before converting", id)
		return
	}

	raw, err := os.ReadFile(filepath.Join(source.SavesDir, "nauvis.zip"))
	if err != nil {
		fail(w, http.StatusBadRequest, "%s has no nauvis.zip to convert: %s", name, err)
		return
	}

	targetName := uniqueConvertedName(name)
	previous := activeProfile()
	target, err := createActiveProfile(targetName, profile.TypeMulti, previous)
	if err != nil {
		fail(w, http.StatusConflict, "%s", err)
		return
	}
	_ = os.WriteFile(filepath.Join(target.Dir, "original_save.zip"), raw, 0o644)

	result, err := convertActiveProfile(target, raw, name+"-source")
	if err != nil {
		abandonProfile(target, previous)
		fail(w, http.StatusBadGateway, "the Solo world could not be converted: %s", err)
		return
	}

	WriteResponse(w, map[string]any{
		"profile": target.Name,
		"source":  name,
		"type":    profile.TypeMulti,
		"servers": result.Servers,
	})
}

// createActiveProfile creates a profile, carries the previous profile's settings and mods
// into it, makes it active and seeds the fleet's required entries. It is the common front
// half of a new world and a Solo conversion.
func createActiveProfile(name, kind string, previous profile.Paths) (profile.Paths, error) {
	paths, err := profile.Create(name, profileDefaultsOfKind(kind))
	if err != nil {
		return profile.Paths{}, err
	}

	if previous.Dir != "" && previous.Dir != paths.Dir {
		copyProfileSettings(previous, paths)
		if err := copyModSet(previous, paths); err != nil {
			log.Printf("profile create: could not copy the mod set: %v", err)
		}
	}

	if err := profile.Activate(name); err != nil {
		return profile.Paths{}, err
	}
	setCurrentProfile(paths)
	resetForProfile()
	ensureModSet()
	// A new profile starts with debug mode off. The archive is still installed so the
	// operator can enable it from the Debug page without a download.
	setMu.Lock()
	set := loadModSet()
	for i := range set.Mods {
		if set.Mods[i].Name == debugMod {
			set.Mods[i].Enabled = false
			break
		}
	}
	_ = saveModSet(set)
	setMu.Unlock()
	return paths, nil
}

// copyProfileSettings carries the generated/profile-level settings that are not mods.
// The target already has defaults, so a missing source file is harmless.
func copyProfileSettings(from, to profile.Paths) {
	for _, name := range []string{"config.ini", "server-settings.json", "map-gen-settings.json"} {
		source := filepath.Join(from.Dir, name)
		if _, err := os.Stat(source); err != nil {
			continue
		}
		if err := copyFile(source, filepath.Join(to.Dir, name)); err != nil {
			log.Printf("profile create: could not copy %s: %v", name, err)
		}
	}
}

// generateMultiSource creates the one save the converter starts from. It uses the
// manager's own Factorio and the active profile's complete mod set; no node is started.
func generateMultiSource(paths profile.Paths) ([]byte, error) {
	modArchive, err := fleetModArchive()
	if err != nil {
		return nil, err
	}
	gameDir, err := managerFactorioDir()
	if err != nil {
		return nil, err
	}
	mapGen, err := os.ReadFile(paths.MapGen)
	if err != nil {
		return nil, fmt.Errorf("reading the profile's map generator settings: %w", err)
	}

	raw, err := converter.Create(context.Background(), converter.CreateConfig{
		FactorioDir: gameDir,
		WorkDir:     statePath("new-world"),
		SaveName:    paths.Name + "-new",
		ModArchive:  modArchive,
		MapGen:      mapGen,
	})
	if err != nil {
		return nil, err
	}
	log.Printf("profile: generated a new source world for %s", paths.Name)
	return raw, nil
}

// convertActiveProfile runs the existing conversion into the already-active target and
// installs the resulting saves. The target is left active when this returns.
func convertActiveProfile(target profile.Paths, raw []byte, sourceName string) (*convertResult, error) {
	fleetOperation()
	holdWatchdogFor(6 * time.Hour)
	defer holdWatchdogFor(watchdogQuiet)

	conversion.start(sourceName, len(registry.Hosted()))
	result, err := convertSave(sourceName, raw)
	conversion.finish(err)
	if err != nil {
		return nil, err
	}

	archive := filepath.Join(fleetSavesDir(), sourceName+"_converted.zip")
	if err := extractConvertedSaves(archive, target); err != nil {
		return nil, fmt.Errorf("the converted saves were not written: %w", err)
	}
	_ = os.MkdirAll(target.MetaDir, 0o755)
	_ = os.WriteFile(filepath.Join(target.MetaDir, "loaded"), []byte(sourceName+"_converted"), 0o644)

	if meta, err := profile.LoadMeta(target); err == nil {
		meta.Type = profile.TypeMulti
		meta.FactorioVersion = currentFleetVersion()
		_ = profile.SaveMeta(target, meta)
	}
	log.Printf("profile: converted %s into %s", sourceName, target.Name)
	return result, nil
}

// abandonProfile puts the previous profile back and removes a target that never became a
// usable world. If there was no previous profile, it cannot delete the active target; the
// profile remains visible so the failure can be inspected.
func abandonProfile(target, previous profile.Paths) {
	if previous.Dir == "" {
		return
	}
	if err := profile.Activate(previous.Name); err != nil {
		log.Printf("profile create: could not restore %s after a failed conversion: %v", previous.Name, err)
		return
	}
	setCurrentProfile(previous)
	resetForProfile()
	ensureModSet()
	if err := profile.Delete(target.Name); err != nil {
		log.Printf("profile create: could not remove failed profile %s: %v", target.Name, err)
	}
}

// uniqueConvertedName appends _converted, then _converted1, _converted2, and so on.
func uniqueConvertedName(source string) string {
	suffix := convertedSuffix
	maxBase := 63 - len(suffix)
	base := source
	if len(base) > maxBase {
		base = strings.TrimRight(base[:maxBase], "-")
	}
	candidate := base + suffix
	for n := 1; profileExists(candidate); n++ {
		candidate = fmt.Sprintf("%s%s%d", base, suffix, n)
	}
	return candidate
}

func profileExists(name string) bool {
	_, err := os.Stat(profile.PathsFor(name).Dir)
	return err == nil
}
