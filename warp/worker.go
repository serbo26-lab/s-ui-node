package warp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var ErrRateLimited = errors.New("warp_rate_limited")

type Register func(context.Context) (Credentials, error)

// The database owns the queue. A wakeup is only a hint, including on restart.
var wake = make(chan struct{}, 1)

func Notify() {
	select {
	case wake <- struct{}{}:
	default:
	}
}

func Request(db *gorm.DB, clientID, profileID uint, manual bool) error {
	change := db.Model(&model.WarpAssignment{}).Where(byPair, clientID, profileID).Where("cursor = 0").Updates(map[string]any{"cursor": 1, "manual": manual, "retry": !manual})
	if change.Error != nil {
		return change.Error
	}
	if change.RowsAffected != 1 {
		return errors.New("warp_busy")
	}
	Notify()
	return nil
}

// Start runs one registrar for the panel. Never hold a SQLite transaction
// while waiting for Cloudflare. Cancellation joins the worker before restart.
func Start(db *gorm.DB, register Register) context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		Notify()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			for ctx.Err() == nil {
				worked, err := step(ctx, db, register)
				if err == nil && !worked {
					break
				}
				wait := time.Second
				if err != nil {
					wait = 30 * time.Second
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

type job struct {
	model.WarpAssignment
	owner  int64
	number uint
}

func (j *job) choose(db *gorm.DB) error {
	var c model.Client
	if err := db.Where("id = ?", j.ClientID).Find(&c).Error; err != nil {
		return err
	}
	if c.Id == 0 {
		return nil
	}
	j.owner = c.CreatedAt
	var rows []model.WarpRegistration
	if err := db.Where(byPair, j.ClientID, j.ProfileID).Where("owner_created = ?", j.owner).Order("number").Find(&rows).Error; err != nil {
		return err
	}
	var last, done, failed uint
	for _, row := range rows {
		last = row.Number
		if _, ok := decode(row); ok || row.Number < j.Cursor {
			done++
		} else if failed == 0 {
			failed = row.Number
		}
	}
	if j.Manual {
		j.number = last + 1
		return nil
	}
	policy, err := EffectivePolicy(db, c)
	if err != nil {
		return err
	}
	if done >= max(1, uint(policy.Limit)) && !(j.Retry && failed != 0) {
		return nil
	}
	j.number = last + 1
	if failed != 0 {
		j.number = failed
	}
	return nil
}

func (j *job) selectNext(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("cursor > 0").Order("cursor,client_id,profile_id").Limit(1).Find(&j.WarpAssignment).Error; err != nil {
			return err
		}
		if j.ClientID == 0 {
			return nil
		}
		if err := j.choose(tx); err != nil {
			return err
		}
		if j.number == 0 {
			return tx.Model(&j.WarpAssignment).Updates(map[string]any{"cursor": 0, "retry": false}).Error
		}
		return nil
	})
}

func step(ctx context.Context, db *gorm.DB, register Register) (bool, error) {
	var j job
	err := j.selectNext(db)
	if err != nil || j.ClientID == 0 || j.number == 0 {
		return j.ClientID != 0, err
	}
	c, regErr := register(ctx)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	row := model.WarpRegistration{ClientID: j.ClientID, ProfileID: j.ProfileID, Number: j.number, OwnerCreated: j.owner}
	if regErr != nil || !c.Valid() {
		row.Error = "registration"
	} else {
		row.Data, err = json.Marshal(c)
		if err != nil {
			return false, err
		}
	}
	return true, db.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&model.Client{}).Where("id = ? AND created_at = ?", j.ClientID, j.owner).Count(&count).Error; err != nil || count == 0 {
			return err
		}
		// A concurrent detach keeps the completed key but cancels further work.
		if err := tx.Session(&gorm.Session{Logger: logger.Discard}).Save(&row).Error; err != nil {
			return err
		}
		next := j.number + 1
		if j.Manual || errors.Is(regErr, ErrRateLimited) {
			next = 0
		}
		return tx.Model(&model.WarpAssignment{}).Where(byPair, j.ClientID, j.ProfileID).
			Where("cursor = ? AND manual = ?", j.Cursor, j.Manual).Updates(map[string]any{"cursor": next, "manual": false, "retry": j.Retry && next > 0}).Error
	})
}
