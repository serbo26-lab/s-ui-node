package panel

import (
	"fmt"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type excessHistory struct {
	ClientID       uint
	CreatedAt      int64
	LastExceededAt int64
}

// Only current client identities can be returned. Zero denotes no recorded
// confirmed excess; a missing row or failed read is unavailable.
func (s *Store) ExcessHistory(ids []uint) (map[uint]excessHistory, error) {
	result := map[uint]excessHistory{}
	if len(ids) == 0 {
		return result, nil
	}
	var rows []excessHistory
	err := s.db.Table("clients AS c").
		Select("c.id AS client_id, c.created_at, COALESCE(e.last_exceeded_at, 0) AS last_exceeded_at").
		Joins("LEFT JOIN ip_control_excess AS e ON e.client_id = c.id AND e.created_at = c.created_at").
		Where("c.id IN ?", ids).Scan(&rows).Error
	for _, row := range rows {
		result[row.ClientID] = row
	}
	return result, err
}

func (s *Store) activeExcesses() (map[string]bool, error) {
	var rows []ipmodel.Excess
	err := s.db.Where("active = ?", true).Find(&rows).Error
	active := map[string]bool{}
	for _, row := range rows {
		active[fmt.Sprintf("%d:%d", row.ClientID, row.CreatedAt)] = true
	}
	return active, err
}

// The event and durable episode transition must commit together. Changes are
// infrequent; no write occurs for a repeated observation.
func (s *Store) saveAdmissionEvents(events []ipmodel.Event, changes []ipmodel.Excess) error {
	if len(events) == 0 && len(changes) == 0 {
		return nil
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if len(events) > 0 {
			if err := tx.Create(&events).Error; err != nil {
				return err
			}
		}
		for _, change := range changes {
			if err := saveExcessTransition(tx, change); err != nil {
				return err
			}
		}
		return nil
	})
}

func saveExcessTransition(tx *gorm.DB, change ipmodel.Excess) error {
	if !change.Active {
		return tx.Model(&ipmodel.Excess{}).Where("client_id = ? AND created_at = ?", change.ClientID, change.CreatedAt).
			Update("active", false).Error
	}
	// A controller observation can outlive a client deletion or ID recycling.
	// Never recreate history for a removed identity.
	var count int64
	if err := tx.Table("clients").Where("id = ? AND created_at = ?", change.ClientID, change.CreatedAt).Count(&count).Error; err != nil || count == 0 {
		return err
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "client_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"created_at", "last_exceeded_at", "active"}),
	}).Create(&change).Error
}
