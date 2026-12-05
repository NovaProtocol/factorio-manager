package api

import (
	"encoding/json"
	"log"
	"os"
	"time"

	"gorm.io/gorm"

	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

type platformInstanceRow struct {
	Instance string `gorm:"primaryKey;size:64"`
	Updated  time.Time
}

func (platformInstanceRow) TableName() string { return "platform_instances" }

type platformInventoryRow struct {
	Instance      string `gorm:"primaryKey;size:64"`
	Name          string `gorm:"primaryKey;size:255"`
	PlatformIndex uint32 `gorm:"primaryKey;column:platform_index"`
	State         string `gorm:"size:32"`
	Location      string `gorm:"size:128"`
	Connection    string `gorm:"size:128"`
	Distance      float64
	Paused        bool
	Hub           uint32
	Bays          *int
	Asteroids     *int
	Other         *int
	Layout        string `gorm:"type:text"`
	RequestHash   uint32
	CargoJSON     string `gorm:"type:text"`
	RequestsJSON  string `gorm:"type:text"`
	Hash          uint32
	Updated       time.Time
}

func (platformInventoryRow) TableName() string { return "platform_inventory" }

type platformAuditRow struct {
	Instance   string `gorm:"primaryKey;size:64"`
	TotalsJSON string `gorm:"type:text"`
	Updated    time.Time
}

func (platformAuditRow) TableName() string { return "platform_audits" }

func (s *platformStore) load() {
	if s.db == nil {
		s.loadLegacyJSON()
		return
	}

	var instances []platformInstanceRow
	if err := s.db.Find(&instances).Error; err != nil {
		log.Printf("platforms: could not read instances from sqlite: %v", err)
		return
	}

	var rows []platformInventoryRow
	if err := s.db.Find(&rows).Error; err != nil {
		log.Printf("platforms: could not read inventory from sqlite: %v", err)
		return
	}

	for _, row := range rows {
		meta := platformMeta{
			Index:       row.PlatformIndex,
			Name:        row.Name,
			State:       row.State,
			Location:    row.Location,
			Connection:  row.Connection,
			Distance:    row.Distance,
			Paused:      row.Paused,
			Hub:         row.Hub,
			Bays:        row.Bays,
			Asteroids:   row.Asteroids,
			Other:       row.Other,
			Layout:      row.Layout,
			RequestHash: row.RequestHash,
		}
		copy := &platformCopy{
			Meta:     meta,
			Cargo:    decodePlatformItems(row.CargoJSON),
			Requests: decodePlatformRequests(row.RequestsJSON),
			Hash:     row.Hash,
			Updated:  row.Updated,
		}
		if s.instances[row.Instance] == nil {
			s.instances[row.Instance] = map[string]*platformCopy{}
		}
		s.instances[row.Instance][platformKey(row.Name, row.PlatformIndex)] = copy
	}

	for _, row := range instances {
		s.updated[row.Instance] = row.Updated
	}

	var audits []platformAuditRow
	if err := s.db.Find(&audits).Error; err != nil {
		log.Printf("platforms: could not read audits from sqlite: %v", err)
		return
	}
	for _, row := range audits {
		s.audits[row.Instance] = decodePlatformTotals(row.TotalsJSON)
		s.auditAt[row.Instance] = row.Updated
	}

	if len(instances) == 0 && len(rows) == 0 && len(audits) == 0 {
		s.loadLegacyJSON()
		if s.dirty {
			s.save()
		}
	}
}

func (s *platformStore) save() {
	s.mu.Lock()
	if !s.dirty || s.db == nil {
		s.mu.Unlock()
		return
	}

	instanceRows := make([]platformInstanceRow, 0, len(s.updated))
	inventoryRows := make([]platformInventoryRow, 0, len(s.instances))
	auditRows := make([]platformAuditRow, 0, len(s.audits))

	for instance, updated := range s.updated {
		instanceRows = append(instanceRows, platformInstanceRow{Instance: instance, Updated: updated})
	}
	for instance, copies := range s.instances {
		for _, copy := range copies {
			cargo, _ := json.Marshal(copy.Cargo)
			requests, _ := json.Marshal(copy.Requests)
			inventoryRows = append(inventoryRows, platformInventoryRow{
				Instance:      instance,
				Name:          copy.Meta.Name,
				PlatformIndex: copy.Meta.Index,
				State:         copy.Meta.State,
				Location:      copy.Meta.Location,
				Connection:    copy.Meta.Connection,
				Distance:      copy.Meta.Distance,
				Paused:        copy.Meta.Paused,
				Hub:           copy.Meta.Hub,
				Bays:          copy.Meta.Bays,
				Asteroids:     copy.Meta.Asteroids,
				Other:         copy.Meta.Other,
				Layout:        copy.Meta.Layout,
				RequestHash:   copy.Meta.RequestHash,
				CargoJSON:     string(cargo),
				RequestsJSON:  string(requests),
				Hash:          copy.Hash,
				Updated:       copy.Updated,
			})
		}
	}
	for instance, totals := range s.audits {
		raw, _ := json.Marshal(totals)
		updated := s.auditAt[instance]
		auditRows = append(auditRows, platformAuditRow{
			Instance:   instance,
			TotalsJSON: string(raw),
			Updated:    updated,
		})
	}
	s.dirty = false
	s.mu.Unlock()

	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM platform_inventory").Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM platform_instances").Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM platform_audits").Error; err != nil {
			return err
		}
		if len(instanceRows) > 0 {
			if err := tx.CreateInBatches(instanceRows, 100).Error; err != nil {
				return err
			}
		}
		if len(inventoryRows) > 0 {
			if err := tx.CreateInBatches(inventoryRows, 100).Error; err != nil {
				return err
			}
		}
		if len(auditRows) > 0 {
			if err := tx.CreateInBatches(auditRows, 100).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		log.Printf("platforms: could not write the sqlite store: %v", err)
	}
}

// resetPlatformState drops every cached copy, audit and timestamp. A profile switch is a
// different world: its platforms may share names with the old ones but none of the cargo,
// requests or audit figures are the same.
func resetPlatformState() {
	platformState.mu.Lock()
	defer platformState.mu.Unlock()

	platformState.instances = map[string]map[string]*platformCopy{}
	platformState.audits = map[string]map[string]int64{}
	platformState.auditDiff = map[string]map[string]int64{}
	platformState.auditAt = map[string]time.Time{}
	platformState.auditParts = map[string]map[int]map[string]int64{}
	platformState.updated = map[string]time.Time{}
	platformState.epoch = map[string]string{}
	platformState.seq = map[string]uint64{}
	platformState.assembling = map[string]*hubAssembly{}
	platformState.dirty = false

	if platformState.db != nil {
		platformState.db.Where("1 = 1").Delete(&platformInstanceRow{})
		platformState.db.Where("1 = 1").Delete(&platformInventoryRow{})
		platformState.db.Where("1 = 1").Delete(&platformAuditRow{})
	}
}

func (s *platformStore) loadLegacyJSON() {
	raw, err := os.ReadFile(profileMetaPath("platforms.json"))
	if err != nil {
		return
	}
	var stored storedPlatforms
	if err := json.Unmarshal(raw, &stored); err != nil {
		log.Printf("platforms: the old store on disk is unreadable: %v", err)
		return
	}
	if stored.Instances != nil {
		s.instances = stored.Instances
	}
	if stored.Audits != nil {
		s.audits = stored.Audits
	}
	if stored.AuditDiff != nil {
		s.auditDiff = stored.AuditDiff
	}
	if stored.Updated != nil {
		s.updated = stored.Updated
	}
	if stored.AuditAt != nil {
		s.auditAt = stored.AuditAt
	}
	s.dirty = true
	log.Printf("platforms: imported the old platforms.json into sqlite")
}

func decodePlatformItems(raw string) []platformItem {
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var items []platformItem
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil
	}
	return items
}

func decodePlatformRequests(raw string) []platformRequest {
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var requests []platformRequest
	if err := json.Unmarshal([]byte(raw), &requests); err != nil {
		return nil
	}
	return requests
}

func decodePlatformTotals(raw string) map[string]int64 {
	if raw == "" || raw == "null" {
		return map[string]int64{}
	}
	totals := map[string]int64{}
	if err := json.Unmarshal([]byte(raw), &totals); err != nil {
		return map[string]int64{}
	}
	return totals
}

func startPlatformStore() {
	if auth.db != nil {
		if err := auth.db.AutoMigrate(&platformInstanceRow{}, &platformInventoryRow{}, &platformAuditRow{}); err != nil {
			log.Printf("platforms: could not create the sqlite tables: %v", err)
			return
		}
		platformState.db = auth.db
	}
	platformState.load()
	safego.Go("the platform store saver", func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			safego.Do("saving the platform store", platformState.save)
		}
	})
}
