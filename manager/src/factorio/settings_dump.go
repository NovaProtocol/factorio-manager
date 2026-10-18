package factorio

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// What the game writes when it is asked to dump its data.
const SettingsDumpName = "mod-settings-dump.json"

// DumpSettingsReference runs the manager's own game and returns what the enabled mods declare.
//
// A dump needs no world: the game stops once it has loaded the mods' data, so this is the run a
// server does before it opens a save, without a save. On the fleet's mod set it takes about
// three seconds.
//
// The write path is the binary's own directory rather than wherever the process was started --
// Factorio resolves it from the executable unless a config says otherwise -- so the dump is read
// from beside the game. That is also where the game's own mod-settings.dat lands, which is the
// file a server needs before it can hold settings at all.
func DumpSettingsReference(gameDir, modsDir string) (*SettingsReference, error) {
	binary := filepath.Join(gameDir, "bin", "x64", "factorio")
	if _, err := os.Stat(binary); err != nil {
		return nil, fmt.Errorf("the manager has no Factorio at %s: %v", binary, err)
	}

	command := exec.Command(binary, "--dump-data", "--mod-directory", modsDir)
	command.Dir = gameDir

	if output, err := command.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("the game could not dump its data: %v (%s)", err, strings.TrimSpace(string(output)))
	}

	raw, err := os.ReadFile(filepath.Join(gameDir, "script-output", SettingsDumpName))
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
	texts := LoadLocaleTexts(modsDir, gameDir, "en")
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

	reference.Mods = EnabledModSet(modsDir)
	reference.TakenAt = time.Now()

	return reference, nil
}
