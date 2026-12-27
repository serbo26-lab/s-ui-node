package warp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// Only a definite rejection can safely re-enter automatic provisioning.
var ErrRegistrationRejected = errors.New("warp: registration failed")

const registrationRejected = "registration_rejected"

type Register func(context.Context, Credentials, func(Credentials) error) (Credentials, error)

// The database owns the queue. A wakeup is only a hint, including on restart.
var wake = make(chan struct{}, 1)

func Notify() {
	select {
	case wake <- struct{}{}:
	default:
	}
}

type queueAction uint8

const (
	queueRestore queueAction = iota
	queueAdd
	queueRetry
)

func Request(db *gorm.DB, clientID, profileID uint, manual bool) error {
	err := db.Transaction(func(tx *gorm.DB) error {
		if !manual {
			return enqueue(tx, clientID, profileID, queueRetry)
		}
		policy, err := ReadRegistrationPolicy(tx)
		if err != nil {
			return err
		}
		if policy.ByIP {
			return enqueue(tx, clientID, profileID, queueAdd)
		}
		// Restoring one slot never authorizes retrying another uncertain key.
		if err := restoreRemoved(tx, clientID, profileID, policy.FixedCount); err != nil {
			return err
		}
		return enqueue(tx, clientID, profileID, queueRestore)
	})
	if err == nil {
		Notify()
	}
	return err
}

func enqueue(db *gorm.DB, clientID, profileID uint, action queueAction) error {
	change := db.Model(&model.WarpAssignment{}).Where(byPair, clientID, profileID).Where("cursor = 0").
		Updates(map[string]any{"cursor": 1, "manual": action == queueAdd, "retry": action == queueRetry})
	if change.Error != nil {
		return change.Error
	}
	if change.RowsAffected != 1 {
		return errors.New("warp_busy")
	}
	return nil
}

// Start runs one registrar for the panel. Never hold a SQLite transaction
// while waiting for Cloudflare. Cancellation joins the worker before restart.
func Start(db *gorm.DB, register Register, revoke Revoke) context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		var nextScan time.Time
		Notify()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-ticker.C:
			}
			for ctx.Err() == nil {
				if err := scanExpired(db, &nextScan); err != nil {
					break
				}
				worked, err := processQueue(ctx, db, register, revoke)
				if err == nil && !worked {
					break
				}
				const registrationInterval = 10 * time.Second
				wait := registrationInterval
				if err != nil {
					wait = 30 * time.Second
				}
				if errors.Is(err, ErrRateLimited) {
					wait = max(registrationInterval, time.Until(retryDeadline(err)))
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

func scanExpired(db *gorm.DB, nextScan *time.Time) error {
	now := time.Now()
	if now.Before(*nextScan) {
		return nil
	}
	if err := QueueExpired(db, now.Unix()); err != nil {
		return err
	}
	*nextScan = time.Now().Add(30 * time.Second)
	return nil
}

func processQueue(ctx context.Context, db *gorm.DB, register Register, revoke Revoke) (bool, error) {
	if err := providerBackoff(db); err != nil {
		return false, err
	}
	if worked, err := runRevocation(ctx, db, revoke); worked || err != nil {
		return worked, err
	}
	return registerNext(ctx, db, register)
}

type job struct {
	model.WarpAssignment
	owner           int64
	number          uint
	retryingUnknown bool
}

var errJobGone = errors.New("warp: assignment or client removed")

// Only the single registrar can reserve a nonzero slot. A replacement
// assignment starts at slot zero even if it has the same cursor. Use
// j.number, since j.Slot is the value from before the reservation.
func (j job) reservation(tx *gorm.DB) *gorm.DB {
	return tx.Model(&model.WarpAssignment{}).Where(byPair, j.ClientID, j.ProfileID).
		Where("cursor = ? AND slot = ? AND manual = ? AND COALESCE(retry, 0) = ?", j.Cursor, j.number, j.Manual, j.Retry)
}

func (j *job) choose(db *gorm.DB) error {
	var c model.Client
	if err := db.Where("id = ?", j.ClientID).Find(&c).Error; err != nil {
		return err
	}
	if c.Id == 0 || expired(&c, time.Now().Unix()) {
		return nil
	}
	j.owner = c.CreatedAt
	if j.Slot != 0 {
		var slot model.WarpRegistration
		if err := db.Where(byPair, j.ClientID, j.ProfileID).Where("number = ?", j.Slot).Find(&slot).Error; err != nil {
			return err
		}
		if slot.Action != "" {
			return j.chooseNextSlot(db, c)
		}
		j.number = j.Slot
		if j.Manual || j.Retry {
			return nil
		}
		// Finish an accepted registration even if it is now surplus.
		// Before another automatic POST, recheck the current registration target.
		saved, _, err := j.credentials(db)
		if err != nil || saved.DeviceID != "" {
			return err
		}
		j.number = 0
	}
	return j.chooseNextSlot(db, c)
}

func registrationSlots(rows []model.WarpRegistration, cursor uint) (last, done, failed, replacement uint) {
	for _, row := range rows {
		last = row.Number
		if row.Action == expireAction {
			continue
		}
		if row.Action != "" || row.Error == removedSlot {
			done++
			continue
		}
		if row.Error == replaceSlot {
			return last, done, failed, row.Number
		}
		if _, ok := decode(row); ok || row.Number < cursor {
			done++
		} else if failed == 0 {
			failed = row.Number
		}
	}
	return last, done, failed, 0
}

func (j *job) chooseNextSlot(db *gorm.DB, c model.Client) error {
	var rows []model.WarpRegistration
	if err := db.Where(byPair, j.ClientID, j.ProfileID).Where("owner_created = ?", j.owner).Order("number").Find(&rows).Error; err != nil {
		return err
	}
	last, done, failed, replacement := registrationSlots(rows, j.Cursor)
	if replacement != 0 {
		j.number = replacement
		return nil
	}
	if j.Manual {
		j.number = last + 1
		return nil
	}
	policy, err := EffectivePolicy(db, c)
	if err != nil {
		return err
	}
	retrySurplus := j.Retry && failed != 0 && !policy.fixed()
	if done >= max(1, uint(policy.Limit)) && !retrySurplus {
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
			return tx.Model(&j.WarpAssignment).Updates(map[string]any{"cursor": 0, "slot": 0, "manual": false, "retry": false}).Error
		}
		// Keep j.Slot as read from the queue to distinguish a resume from a fresh retry.
		return tx.Model(&model.WarpAssignment{}).Where(byPair, j.ClientID, j.ProfileID).Update("slot", j.number).Error
	})
}

// Version each incomplete save, including the checkpoint before a POST.
// Even after a crash or a second lost response, an earlier confirmation
// cannot match. A read never generates a revision or derives it from a key.
func (j job) registration(c Credentials, failed bool) (model.WarpRegistration, error) {
	row := model.WarpRegistration{ClientID: j.ClientID, ProfileID: j.ProfileID, Number: j.number, OwnerCreated: j.owner}
	data := registrationData{Credentials: c}
	if failed || !c.Valid() {
		row.Error = "registration"
		data.Revision = rand.Text()
	}
	var err error
	row.Data, err = json.Marshal(data)
	return row, err
}

func (j job) checkpoint(db *gorm.DB, c Credentials) error {
	row, err := j.registration(c, false)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var count int64
		owner := tx.Model(&model.Client{}).Where("id = ? AND created_at = ?", j.ClientID, j.owner)
		// Check the reservation at the pre-POST checkpoint. Once accepted,
		// the device belongs to the client even after a concurrent detach.
		if c.DeviceID == "" {
			owner = owner.Where("EXISTS (?)", j.reservation(tx).Select("1")).
				Where("enable = ? OR COALESCE(expiry, 0) <= 0 OR expiry > ?", true, time.Now().Unix())
		}
		if err := owner.Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return errJobGone
		}
		return saveRegistration(tx, &row)
	})
}

// Do not clear an expiry queued during the registration HTTP request.
func saveRegistration(tx *gorm.DB, row *model.WarpRegistration) error {
	return tx.Session(&gorm.Session{Logger: logger.Discard}).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "client_id"}, {Name: "profile_id"}, {Name: "number"}},
		DoUpdates: clause.AssignmentColumns([]string{"owner_created", "error", "data"}),
	}).Create(row).Error
}

func registerNext(ctx context.Context, db *gorm.DB, register Register) (bool, error) {
	var j job
	err := j.selectNext(db)
	if err != nil || j.ClientID == 0 || j.number == 0 {
		return j.ClientID != 0, err
	}
	c, unknown, err := j.credentials(db)
	if err != nil {
		return false, err
	}
	// A nonzero slot is a resumed attempt, possibly interrupted after
	// sending its own POST. Only a fresh Retry can resubmit an unknown key.
	j.retryingUnknown = unknown && j.Retry && j.Slot == 0
	var regErr error
	if (!unknown || j.retryingUnknown) && !c.Valid() {
		c, regErr = register(ctx, c, func(value Credentials) error { return j.checkpoint(db, value) })
	}
	if ctx.Err() != nil && !errors.Is(regErr, ErrRateLimited) {
		return false, ctx.Err()
	}
	if errors.Is(regErr, errJobGone) {
		// The client disappeared or the reservation expired before POST.
		// Do not record a spurious device or advance a replacement.
		return true, nil
	}
	return true, j.finish(db, c, regErr)
}

func (j job) credentials(db *gorm.DB) (Credentials, bool, error) {
	var previous model.WarpRegistration
	err := db.Where(byPair, j.ClientID, j.ProfileID).Where("number = ? AND owner_created = ?", j.number, j.owner).Find(&previous).Error
	if err != nil {
		return Credentials{}, false, err
	}
	var c Credentials
	if len(previous.Data) > 0 {
		if err := json.Unmarshal(previous.Data, &c); err != nil {
			return c, false, errors.New("warp_registration")
		}
	}
	// A saved key without an identity may already have reached the provider.
	// This includes checkpoints from older panels.
	return c, c.unconfirmed(previous.Error), nil
}

func (c Credentials) unconfirmed(reason string) bool {
	return reason == "registration" && c.PrivateKey != "" && c.DeviceID == ""
}

func (j job) finish(db *gorm.DB, c Credentials, regErr error) error {
	row, err := j.registration(c, regErr != nil)
	if err != nil {
		return err
	}
	// Rejecting a retry says nothing about an earlier unanswered POST.
	// Keep the original uncertainty until we have a device identity.
	unresolved := j.retryingUnknown && c.DeviceID == ""
	if errors.Is(regErr, ErrRegistrationRejected) && !unresolved {
		row.Error = registrationRejected
	}
	var limited *RateLimitError
	if errors.Is(regErr, ErrRateLimited) {
		limited = &RateLimitError{Until: retryDeadline(regErr)}
		if !unresolved {
			row.Error = "rate_limited"
		}
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		return j.saveResult(tx, row, limited, unresolved)
	})
	if limited != nil {
		return errors.Join(limited, err)
	}
	return err
}

func (j job) saveResult(tx *gorm.DB, row model.WarpRegistration, limited *RateLimitError, unresolved bool) error {
	if limited != nil {
		if err := saveProviderBackoff(tx, limited.Until); err != nil {
			return err
		}
	}
	var client model.Client
	if err := tx.Select("id", "created_at", "group").Where("id = ? AND created_at = ?", j.ClientID, j.owner).Find(&client).Error; err != nil || client.Id == 0 {
		return err
	}
	// A concurrent detach keeps the completed key but cancels further work.
	if err := saveRegistration(tx, &row); err != nil {
		return err
	}
	if err := QueueExpired(tx, time.Now().Unix(), client.Id); err != nil {
		return err
	}
	if limited == nil {
		return j.advance(tx, client, row.Error == "")
	}
	if unresolved {
		// A definite 429 lets this assignment retry after the pause.
		// Keep permission on the queue entry by releasing its reservation.
		// The key alone cannot authorize a POST after reassignment.
		return j.reservation(tx).Update("slot", 0).Error
	}
	return nil
}

func (j job) advance(tx *gorm.DB, client model.Client, completed bool) error {
	next := j.number + 1
	if j.Manual {
		// A policy change can only enqueue idle assignments. The newest
		// number may include older failures, so use normal slot selection
		// after success. Never retry a failed manual add in the same pass.
		auto := job{owner: j.owner, WarpAssignment: model.WarpAssignment{
			ClientID: j.ClientID, ProfileID: j.ProfileID, Cursor: next,
		}}
		if completed {
			auto.Cursor = 1
		}
		if err := auto.chooseNextSlot(tx, client); err != nil {
			return err
		}
		next = auto.number
	}
	return j.reservation(tx).Updates(map[string]any{"cursor": next, "slot": 0, "manual": false, "retry": j.Retry && next > 0}).Error
}
