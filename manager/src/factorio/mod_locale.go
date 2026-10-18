package factorio

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The words a mod gives its settings, and which mod each one came from.
//
// The game reports a setting's name as a translation key rather than as text, so the mod's
// locale/<language>/*.cfg is what turns it into something a person can read. That file also
// answers a question the dump cannot: whose setting it is. A locale file lives inside the mod
// that wrote it, so the archive a key came out of is the mod that declared the setting.
//
// It is read from the manager's own copy of the mods, because the manager is what holds the
// fleet's set. A reference taken on a server would describe that server's directory and would
// only exist while that server was up, which is what made the old answer depend on a node.
type LocaleTexts struct {
	Texts map[string]string
	Mods  map[string]string
}

// LoadLocaleTexts reads every mod archive in modsDir, plus the base game's own locale under
// gameDir, keyed the way a localised_name refers to them: "section.key".
func LoadLocaleTexts(modsDir, gameDir, language string) LocaleTexts {
	texts := LocaleTexts{Texts: map[string]string{}, Mods: map[string]string{}}

	entries, err := os.ReadDir(modsDir)
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".zip") {
				readLocaleFromArchive(filepath.Join(modsDir, entry.Name()), language, texts)
			}
		}
	}

	// The base game's own locale, in case a mod refers to a base key rather than one of its
	// own. It is attributed to no mod: it belongs to the game.
	baseDirs, err := filepath.Glob(filepath.Join(gameDir, "data", "*", "locale", language))
	if err == nil {
		for _, dir := range baseDirs {
			files, err := filepath.Glob(filepath.Join(dir, "*.cfg"))
			if err != nil {
				continue
			}
			for _, file := range files {
				if raw, err := os.ReadFile(file); err == nil {
					parseLocaleFile(string(raw), texts, "")
				}
			}
		}
	}

	return texts
}

// EnabledModSet is the sorted list of mods the game would load from this directory right now:
// the enabled names from mod-list.json, plus the archives that are installed.
//
// The file names are in it as well as the names, because a mod can be updated in place under
// the same name, and a reference taken before the update would otherwise still look current.
func EnabledModSet(modsDir string) []string {
	set := []string{}

	if raw, err := os.ReadFile(filepath.Join(modsDir, "mod-list.json")); err == nil {
		var list struct {
			Mods []struct {
				Name    string `json:"name"`
				Enabled bool   `json:"enabled"`
			} `json:"mods"`
		}
		if err := json.Unmarshal(raw, &list); err == nil {
			for _, mod := range list.Mods {
				if mod.Enabled && mod.Name != "" {
					set = append(set, mod.Name)
				}
			}
		}
	}
	sort.Strings(set)

	entries, err := os.ReadDir(modsDir)
	if err == nil {
		files := []string{}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".zip") {
				files = append(files, "file:"+entry.Name())
			}
		}
		sort.Strings(files)
		set = append(set, files...)
	}

	return set
}

func readZipMember(file *zip.File) ([]byte, error) {
	reader, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	return io.ReadAll(reader)
}

func readLocaleFromArchive(path, language string, into LocaleTexts) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return
	}
	defer archive.Close()

	mod := modNameFromFile(filepath.Base(path))

	suffix := "/locale/" + language + "/"
	for _, file := range archive.File {
		name := filepath.ToSlash(file.Name)
		if !strings.Contains(name, suffix) || !strings.HasSuffix(name, ".cfg") {
			continue
		}

		raw, err := readZipMember(file)
		if err != nil {
			continue
		}
		parseLocaleFile(string(raw), into, mod)
	}
}

// modNameFromFile turns "flib_0.17.2.zip" into "flib". The version is the last underscore, and
// a mod's own name may contain one, so only the last is cut.
func modNameFromFile(file string) string {
	name := strings.TrimSuffix(file, ".zip")
	if cut := strings.LastIndex(name, "_"); cut > 0 {
		return name[:cut]
	}
	return name
}

// parseLocaleFile reads "[section]" headers and "key=value" lines. A UTF-8 BOM is stripped,
// since Factorio writes one.
func parseLocaleFile(source string, into LocaleTexts, mod string) {
	source = strings.TrimPrefix(source, "\ufeff")
	section := ""

	for _, line := range strings.Split(source, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}

		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = line[1 : len(line)-1]
			continue
		}

		equals := strings.Index(line, "=")
		if equals < 0 {
			continue
		}

		key := strings.TrimSpace(line[:equals])
		if key == "" {
			continue
		}
		if section != "" {
			key = section + "." + key
		}

		into.Texts[key] = strings.TrimSpace(line[equals+1:])
		if mod != "" {
			if _, taken := into.Mods[key]; !taken {
				into.Mods[key] = mod
			}
		}
	}
}

// renderLocalised turns what the dump reports as a localised_name into text. It accepts a plain
// string, or the list form Factorio uses, where the first element is the key and the rest are
// substituted into __1__, __2__ and so on. It returns "" when the text is not known, so a
// caller can fall back to the raw name.
func renderLocalised(value interface{}, texts map[string]string) string {
	switch typed := value.(type) {
	case string:
		if typed == "" {
			return ""
		}
		if text, ok := texts[typed]; ok {
			return text
		}
		// A literal, already readable string from the mod.
		if strings.ContainsAny(typed, " .") {
			return typed
		}
		return ""

	case []interface{}:
		if len(typed) == 0 {
			return ""
		}

		key, ok := typed[0].(string)
		if !ok {
			return ""
		}

		text, ok := texts[key]
		if !ok {
			return ""
		}

		for i, parameter := range typed[1:] {
			rendered := renderLocalised(parameter, texts)
			if rendered == "" {
				rendered = fmt.Sprintf("%v", parameter)
			}
			text = strings.ReplaceAll(text, fmt.Sprintf("__%d__", i+1), rendered)
		}

		return text
	}

	return ""
}

// stripRichText removes Factorio's inline markup, which a description may use, for example
// "[color=red][!][/color] Biter modifier.". Left alone it would show up as literal tags in a
// table.
func stripRichText(text string) string {
	var out strings.Builder

	for i := 0; i < len(text); {
		if text[i] != '[' {
			out.WriteByte(text[i])
			i++
			continue
		}

		end := strings.IndexByte(text[i:], ']')
		if end < 0 || strings.ContainsAny(text[i:i+end], "\n") {
			out.WriteByte(text[i])
			i++
			continue
		}

		i += end + 1
	}

	return strings.TrimSpace(out.String())
}
