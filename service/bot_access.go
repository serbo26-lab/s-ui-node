package service

import (
	"context"
	"errors"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

// ApplyBotAccess runs only after the paid desired-state transaction committed.
// TryLock avoids reversing the lifecycle->database lock order used by restart.
// The worker will retry while maintenance, startup or restart owns the core.
func ApplyBotAccess(ctx context.Context, tx *gorm.DB, ids []uint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var count int64
	if err := tx.Model(&model.Inbound{}).Where("id IN ? AND enable=?", ids, true).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	if !lifecycleMu.TryLock() {
		return errors.New("local core lifecycle is busy")
	}
	defer lifecycleMu.Unlock()
	if corePtr == nil || !corePtr.IsRunning() || (&ConfigService{}).inMaintenance() {
		return errors.New("local core is unavailable")
	}
	instance := corePtr.GetInstance()
	if instance == nil {
		return errors.New("local core instance is unavailable")
	}
	if err := (&InboundService{}).UpdateInboundsUsers(tx, ids); err != nil {
		return err
	}
	if !corePtr.IsRunning() || corePtr.GetInstance() != instance {
		return errors.New("local core instance changed")
	}
	return ctx.Err()
}
