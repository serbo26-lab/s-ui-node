package botentitlement

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

// ApplyLocal updates users on already running local inbounds. It must not grant
// periods, start a core, perform remote I/O or commit the supplied transaction.
type ApplyLocal func(context.Context, *gorm.DB, []uint) error

type Worker struct {
	db    *gorm.DB
	apply ApplyLocal
	now   func() time.Time
}

func NewWorker(db *gorm.DB, apply ApplyLocal) *Worker {
	return &Worker{db: db, apply: apply, now: time.Now}
}

// Run is owned by the web server lifecycle, never an import-time goroutine.
func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		_ = w.Step(ctx, 32)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *Worker) Step(ctx context.Context, limit int) error {
	if limit < 1 || limit > 100 {
		return botintegration.ErrInput
	}
	now := w.now().Unix()
	if err := w.expireHolds(ctx, limit, now); err != nil {
		return err
	}
	var ids []string
	err := w.db.WithContext(ctx).Model(&model.BotAccessWork{}).
		Where("completed<requested AND next_attempt<=?", now).Order("next_attempt,subscription_id").Limit(limit).Pluck("subscription_id", &ids).Error
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := w.applyOne(ctx, id, now); err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) applyOne(ctx context.Context, id string, now int64) error {
	return w.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var work model.BotAccessWork
		if err := tx.Where("subscription_id=?", id).Take(&work).Error; err != nil {
			return err
		}
		if work.Completed == work.Requested || work.NextAttempt > now {
			return nil
		}
		var binding model.BotSubscriptionBinding
		if err := tx.Where("id=?", id).Take(&binding).Error; err != nil {
			return botintegration.ErrProjection
		}
		if binding.ClientID == nil {
			return tx.Model(&work).Updates(map[string]any{"completed": work.Requested, "last_code": "subscription_retired"}).Error
		}
		var client model.Client
		if err := tx.First(&client, *binding.ClientID).Error; err != nil {
			return err
		}
		ids, err := inboundIDs([]byte(work.InboundsJSON))
		if err != nil {
			return err
		}
		current, err := inboundIDs(client.Inbounds)
		if err != nil {
			return err
		}
		ids = append(ids, current...)
		slices.Sort(ids)
		if w.apply == nil {
			return w.failed(tx, work, now)
		}
		if err := w.apply(ctx, tx, slices.Compact(ids)); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return w.failed(tx, work, now)
		}
		encoded, _ := json.Marshal(current)
		return tx.Model(&work).Updates(map[string]any{"completed": work.Requested, "inbounds_json": string(encoded), "failures": 0, "next_attempt": 0, "last_code": ""}).Error
	})
}

func (w *Worker) failed(tx *gorm.DB, work model.BotAccessWork, now int64) error {
	delay := int64(1) << min(work.Failures, 8)
	return tx.Model(&work).Updates(map[string]any{"failures": min(work.Failures+1, 1000000), "next_attempt": now + delay, "last_code": "local_access_delivery_failed"}).Error
}

func (w *Worker) expireHolds(ctx context.Context, limit int, now int64) error {
	var ids []string
	err := w.db.WithContext(ctx).Model(&model.BotAccessControl{}).
		Joins("JOIN bot_subscription_bindings b ON b.id=bot_access_controls.subscription_id").
		Where("known=1 AND blocked=1 AND blocked_until<=? AND b.client_id IS NOT NULL", now).
		Order("blocked_until,subscription_id").Limit(limit).Pluck("subscription_id", &ids).Error
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := w.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return expireHold(tx, id, now) }); err != nil {
			return err
		}
	}
	return nil
}

func expireHold(tx *gorm.DB, id string, now int64) error {
	policy, err := loadControl(tx, id)
	if err != nil || !policy.Known || !policy.Blocked || policy.BlockedUntil == nil || *policy.BlockedUntil > now {
		return err
	}
	var binding model.BotSubscriptionBinding
	if err := tx.Where("id=?", id).Take(&binding).Error; err != nil {
		return err
	}
	if binding.ClientID == nil {
		return nil
	}
	var client model.Client
	if err := tx.First(&client, *binding.ClientID).Error; err != nil {
		return err
	}
	updated, control, code := planControl(client, policy, ControlTerms{}, now)
	if code != "" {
		return errors.New("expired access control requires review")
	}
	before := nativeState{binding: binding, client: client, control: policy}
	_, _, err = saveDesired(tx, before, updated, control, false, now)
	return err
}
