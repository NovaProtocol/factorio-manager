package factorio

import (
	"log"

	"github.com/go-ini/ini"
)

// Loads config.ini. The caller passes its contents, because the file is one
// server's and this machine is not that server.
func LoadConfig(raw []byte) (map[string]map[string]string, error) {
	cfg, err := ini.Load(raw)
	if err != nil {
		log.Printf("Error loading config.ini: %s", err)
		return nil, err
	}

	result := map[string]map[string]string{}

	sections := cfg.Sections()
	sectionNames := cfg.SectionStrings()
	log.Printf("Appending sections %s to JSON response", sectionNames)
	for _, s := range sections {
		sectionName := s.Name()
		if sectionName == "DEFAULT" {
			continue
		}
		result[sectionName] = map[string]string{}
		result[sectionName] = s.KeysHash()
	}
	log.Printf("Encoding config.ini to JSON")

	return result, nil
}
