package factorio

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// What the game writes when it is asked to dump its data.
const SettingsDumpName = "mod-settings-dump.json"

// One dump at a time. Each run has its own workspace, so two of them would not corrupt
// anything -- they would just start two games to answer the same question.
var dumpMu sync.Mutex

// DumpSettingsReference runs the manager's own game in a workspace of its own and returns
// what the enabled mods declare.
//
// It is the same shape as a conversion: a fresh directory holding a copy of the fleet's mod
// set, a config that keeps every write inside it, and one game process that is gone when the
// answer is in. Nothing it does lands in the manager's install or in the live mod set, so a
// dump can run while the fleet is up and while a conversion is using the same binary.
//
// A dump needs no world: the game stops once it has loaded the mods' data, so this is the run
// a server does before it opens a save, without a save. On the fleet's mod set it takes about
// three seconds.
func DumpSettingsReference(gameDir, modsDir string) (*SettingsReference, error) {
	binary := filepath.Join(gameDir, "bin", "x64", "factorio")
	if _, err := os.Stat(binary); err != nil {
		return nil, fmt.Errorf("the manager has no Factorio at %s: %v", binary, err)
	}

	dumpMu.Lock()
	defer dumpMu.Unlock()

	// The run's own copy of the fleet's set. It is copied rather than pointed at the live
	// directory because the game writes mod-settings.dat beside the mods it loads: a dump
	// against the live directory would rewrite a file the manager is still reading, and a
	// second run would race the first.
	work, err := os.MkdirTemp("", "factorio-settings-")
	if err != nil {
		return nil, fmt.Errorf("could not make a workspace for the dump: %w", err)
	}
	defer os.RemoveAll(work)

	workMods := filepath.Join(work, "mods")
	if err := copyMods(modsDir, workMods); err != nil {
		return nil, err
	}

	// The write path is the executable's directory by default, which is the shared install a
	// conversion is also using. A config of its own sends the log, script-output and
	// mod-settings.dat into the workspace instead.
	if err := writeDumpConfig(work, gameDir); err != nil {
		return nil, err
	}

	command := exec.Command(binary,
		"--config", filepath.Join(work, "config.ini"),
		"--mod-directory", workMods,
		"--dump-data")
	command.Dir = gameDir

	if output, err := command.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("the game could not dump its data: %v (%s)", err, strings.TrimSpace(string(output)))
	}

	raw, err := os.ReadFile(filepath.Join(work, "script-output", SettingsDumpName))
	if err != nil {
		return nil, fmt.Errorf("the game wrote no settings dump: %v", err)
	}

	reference, err := ParseSettingsDump(raw)
	if err != nil {
		return nil, err
	}

	// Most mods do not set localised_name at all, so the game falls back to its own convention:
	// the "mod-setting-name" section of the mod's locale, keyed by the setting's name, with
	// "mod-setting-description" the same for the description. Without these a setting would show
	// as its raw name, and there would be no way to tell which mod it came from.
	texts := LoadLocaleTexts(workMods, gameDir, "en")
	for name, declaration := range reference.Settings {
		label := renderLocalised(declaration.LocalisedName, texts.Texts)
		if label == "" {
			label = texts.Texts["mod-setting-name."+name]
		}
		declaration.Label = stripRichText(label)

		description := renderLocalised(declaration.LocalisedDescription, texts.Texts)
		if description == "" {
			description = texts.Texts["mod-setting-description."+name]
		}
		declaration.Description = stripRichText(description)

		declaration.Mod = texts.Mods["mod-setting-name."+name]
		if declaration.Mod == "" {
			declaration.Mod = texts.Mods["mod-setting-description."+name]
		}

		reference.Settings[name] = declaration
	}

	// The fleet's own list, not the workspace's: the game may rewrite the mod-list.json it
	// was given (adding the official mods it loads), and the staleness key has to be the set
	// the manager is holding, or every reference would look out of date the moment it was
	// taken.
	reference.Mods = EnabledModSet(modsDir)
	reference.TakenAt = time.Now()

	// The run also writes the mod-settings.dat a server needs before it can hold settings at
	// all. It is kept as the fleet's own copy, which is what the page hands to a node that has
	// none -- and it is the copy the next run starts from, so values already chosen survive.
	if settings, err := os.ReadFile(filepath.Join(workMods, ModSettingsFile)); err == nil {
		if err := os.WriteFile(filepath.Join(modsDir, ModSettingsFile), settings, 0o644); err != nil {
			return nil, fmt.Errorf("could not keep the mod settings the dump wrote: %w", err)
		}
	}

	return reference, nil
}

// copyMods takes a whole copy of the fleet's mod set into the run's workspace. Everything is
// copied, not only the enabled archives: mod-list.json decides what the game loads, and the
// settings file it writes back has to start from the values already chosen.
func copyMods(from, to string) error {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return fmt.Errorf("could not make the dump's mods directory: %w", err)
	}

	entries, err := os.ReadDir(from)
	if err != nil {
		return fmt.Errorf("could not read the fleet's mods at %s: %v", from, err)
	}

	for _, entry := range entries {
		source := filepath.Join(from, entry.Name())
		target := filepath.Join(to, entry.Name())

		// Stat rather than DirEntry: a mod set may hold a symlink to an archive elsewhere,
		// and what matters is the thing it points at.
		info, err := os.Stat(source)
		if err != nil {
			return fmt.Errorf("could not read %s: %w", source, err)
		}

		switch {
		case info.IsDir():
			if err := copyTree(source, target); err != nil {
				return err
			}
		case info.Mode().IsRegular():
			if err := copyFile(source, target); err != nil {
				return err
			}
		}
	}

	return nil
}

func copyTree(from, to string) error {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}

	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		source := filepath.Join(from, entry.Name())
		target := filepath.Join(to, entry.Name())

		info, err := os.Stat(source)
		if err != nil {
			return err
		}

		if info.IsDir() {
			if err := copyTree(source, target); err != nil {
				return err
			}
			continue
		}
		if info.Mode().IsRegular() {
			if err := copyFile(source, target); err != nil {
				return err
			}
		}
	}

	return nil
}

func copyFile(from, to string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()

	target, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}

	if _, err := io.Copy(target, source); err != nil {
		target.Close()
		return err
	}
	return target.Close()
}

// writeDumpConfig gives the run a config that reads the game's data and writes everything
// else into the workspace.
func writeDumpConfig(work, gameDir string) error {
	config := fmt.Sprintf("[path]\nread-data=%s\nwrite-data=%s\n",
		filepath.Join(gameDir, "data"), work)

	return os.WriteFile(filepath.Join(work, "config.ini"), []byte(config), 0o644)
}
