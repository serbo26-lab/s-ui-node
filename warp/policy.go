package warp

import (
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func UseIPLimit(db *gorm.DB) (bool, error) {
	var state model.WarpProviderState
	err := db.Where("id = 1").Find(&state).Error
	return state.ByIP, err
}

func SetIPLimitMode(db *gorm.DB, byIP bool) error {
	err := db.Transaction(func(tx *gorm.DB) error {
		state := model.WarpProviderState{ID: 1, ByIP: byIP}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "id"}},
			DoUpdates: clause.AssignmentColumns([]string{"by_ip"}),
		}).Create(&state).Error; err != nil {
			return err
		}
		// Publication follows the policy immediately. Keep surplus keys and
		// leave any in-flight registration or provider cooldown intact.
		if !byIP {
			return nil
		}
		return tx.Model(&model.WarpAssignment{}).Where("cursor = 0").Update("cursor", 1).Error
	})
	if err == nil && byIP {
		Notify()
	}
	return err
}
