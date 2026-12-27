package warp

import (
	"errors"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A fixed count applies to every assigned profile on the panel.
const MaxFixedCount = 100

type RegistrationPolicy struct {
	ByIP       bool   `json:"by_ip"`
	FixedCount uint32 `json:"fixed_count"`
}

func ReadRegistrationPolicy(db *gorm.DB) (RegistrationPolicy, error) {
	var state model.WarpProviderState
	err := db.Where("id = 1").Find(&state).Error
	return RegistrationPolicy{ByIP: state.ByIP, FixedCount: max(1, state.FixedCount)}, err
}

// Older callers only distinguish one registration from IP-based allocation.
func SetIPLimitMode(db *gorm.DB, byIP bool) error {
	return SetRegistrationPolicy(db, RegistrationPolicy{ByIP: byIP, FixedCount: 1})
}

func SetRegistrationPolicy(db *gorm.DB, policy RegistrationPolicy) error {
	if policy.FixedCount == 0 || policy.FixedCount > MaxFixedCount {
		return errors.New("warp_invalid")
	}
	var schedule bool
	err := db.Transaction(func(tx *gorm.DB) error {
		previous, err := ReadRegistrationPolicy(tx)
		if err != nil {
			return err
		}
		// Switching to IP limits retains the last fixed value for the next switch.
		if policy.ByIP {
			policy.FixedCount = previous.FixedCount
		}
		if previous == policy {
			return nil
		}
		state := model.WarpProviderState{ID: 1, ByIP: policy.ByIP, FixedCount: policy.FixedCount}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "id"}},
			DoUpdates: clause.AssignmentColumns([]string{"by_ip", "fixed_count"}),
		}).Create(&state).Error; err != nil {
			return err
		}
		// Smaller limits change publication immediately. Never discard keys,
		// interrupt an active slot or reset the provider's cooldown.
		schedule = policy.ByIP || policy.FixedCount > 1 && (previous.ByIP || policy.FixedCount > previous.FixedCount)
		if !schedule {
			return nil
		}
		return tx.Model(&model.WarpAssignment{}).Where("cursor = 0").Update("cursor", 1).Error
	})
	if err == nil && schedule {
		Notify()
	}
	return err
}
