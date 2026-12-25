package warp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

const (
	removeAction  = "remove"
	replaceAction = "replace"
	expireAction  = "expire"
	removedSlot   = "removed"
	replaceSlot   = "replacement"
)

type Revoke func(context.Context, string, string) error

type RevokeCommand struct {
	Client   uint   `json:"client"`
	Profile  uint   `json:"profile"`
	Number   uint   `json:"number"`
	Revision string `json:"revision"`
	Action   string `json:"action"`
}

// Old profiles have no revision on completed registrations. Bind destructive
// actions to the provider identity, never just a reusable slot number.
func identityRevision(device string) string {
	sum := sha256.Sum256([]byte(device))
	return hex.EncodeToString(sum[:])
}

func QueueRevocation(db *gorm.DB, cmd RevokeCommand) error {
	if cmd.Client == 0 || cmd.Profile == 0 || cmd.Number == 0 || (cmd.Action != removeAction && cmd.Action != replaceAction) {
		return errors.New("warp_invalid")
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		var c model.Client
		if err := tx.First(&c, cmd.Client).Error; err != nil {
			return err
		}
		var row model.WarpRegistration
		if err := tx.Where(byPair, cmd.Client, cmd.Profile).Where("number = ? AND owner_created = ?", cmd.Number, c.CreatedAt).First(&row).Error; err != nil {
			return err
		}
		cred, ok := decode(row)
		if !ok || identityRevision(cred.DeviceID) != cmd.Revision {
			return ErrRetryChanged
		}
		var a model.WarpAssignment
		if err := tx.Where(byPair, cmd.Client, cmd.Profile).Find(&a).Error; err != nil {
			return err
		}
		if a.Cursor != 0 || (cmd.Action == replaceAction && (a.ClientID == 0 || !c.HasAccessAt(time.Now().Unix()))) {
			return errors.New("warp_busy")
		}
		return tx.Model(&row).Update("action", cmd.Action).Error
	})
	if err == nil {
		Notify()
	}
	return err
}

func expired(c *model.Client, now int64) bool {
	return !c.Enable && c.Expiry > 0 && c.Expiry <= now
}

// Persist the transition before a renewal can make old keys visible again.
// Detached profiles are included. A schedule or quota alone is not expiry.
func QueueExpired(tx *gorm.DB, now int64, ids ...uint) error {
	owners := tx.Model(&model.Client{}).Select("1").Where("clients.id = warp_registrations.client_id AND clients.created_at = warp_registrations.owner_created AND clients.enable = ? AND clients.expiry > 0 AND clients.expiry <= ?", false, now)
	rows := tx.Model(&model.WarpRegistration{}).Where("action <> ? AND EXISTS (?)", expireAction, owners)
	if len(ids) > 0 {
		rows = rows.Where("client_id IN ?", ids)
	}
	return rows.Updates(map[string]any{"action": expireAction, "revoke_after": 0}).Error
}

func runRevocation(ctx context.Context, db *gorm.DB, revoke Revoke) (bool, error) {
	if worked, err := runPendingRevocation(ctx, db, revoke); worked || err != nil {
		return worked, err
	}
	var row model.WarpRegistration
	err := db.Where("action <> '' AND revoke_after <= ?", time.Now().Unix()).Order("revoke_after, client_id, profile_id, number").Limit(1).Find(&row).Error
	if err != nil || row.ClientID == 0 {
		return false, err
	}
	var cred Credentials
	if len(row.Data) > 0 {
		err = json.Unmarshal(row.Data, &cred)
	}
	if err == nil && cred.DeviceID == "" && (row.Error == "" || cred.unconfirmed(row.Error)) {
		err = errors.New("warp_registration")
	}
	if err == nil && cred.DeviceID != "" {
		err = revoke(ctx, cred.DeviceID, cred.Token)
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	return true, db.Transaction(func(tx *gorm.DB) error {
		return applyRevocationResult(tx, row, cred, err)
	})
}

func applyRevocationResult(tx *gorm.DB, row model.WarpRegistration, cred Credentials, result error) error {
	var current model.WarpRegistration
	if err := tx.Where(byPair, row.ClientID, row.ProfileID).Where("owner_created = ? AND number = ?", row.OwnerCreated, row.Number).Find(&current).Error; err != nil {
		return err
	}
	if current.ClientID == 0 {
		return finishTransferredRevocation(tx, cred, result)
	}
	if current.Action == "" || !bytes.Equal(current.Data, row.Data) {
		return nil
	}
	if result != nil {
		return deferRevocation(tx, &current, result)
	}
	return finishRevocation(tx, &current)
}

func revocationDeadline(tx *gorm.DB, err error) (int64, error) {
	until := time.Now().Add(time.Minute)
	if errors.Is(err, ErrRateLimited) {
		until = retryDeadline(err)
		if e := saveProviderBackoff(tx, until); e != nil {
			return 0, e
		}
	}
	return until.Unix(), nil
}

func deferRevocation(tx *gorm.DB, row *model.WarpRegistration, err error) error {
	until, err := revocationDeadline(tx, err)
	if err != nil {
		return err
	}
	return tx.Model(row).Update("revoke_after", until).Error
}

func finishRevocation(tx *gorm.DB, row *model.WarpRegistration) error {
	if row.Action == expireAction {
		return tx.Delete(row).Error
	}
	marker := removedSlot
	if row.Action == replaceAction {
		marker = replaceSlot
		var a model.WarpAssignment
		if err := tx.Where(byPair, row.ClientID, row.ProfileID).Find(&a).Error; err != nil {
			return err
		}
		if a.ClientID == 0 {
			return tx.Delete(row).Error
		}
		if a.Cursor == 0 {
			if err := tx.Model(&a).Update("cursor", 1).Error; err != nil {
				return err
			}
		}
	}
	// Preserve a manually emptied slot across unrelated edits. A replacement
	// goes through the normal registrar, including checkpoint and backoff.
	return tx.Model(row).Updates(map[string]any{"data": nil, "error": marker, "action": "", "revoke_after": 0}).Error
}

// In single mode an explicit Add is allowed after manual removal. An
// unrelated client edit or a second click must not allocate another key.
func restoreRemoved(db *gorm.DB, client, profile uint) error {
	err := db.Transaction(func(tx *gorm.DB) error {
		var c model.Client
		if err := tx.First(&c, client).Error; err != nil {
			return err
		}
		if !c.HasAccessAt(time.Now().Unix()) {
			return errors.New("warp_invalid")
		}
		var rows []model.WarpRegistration
		if err := tx.Where(byPair, client, profile).Where("owner_created = ?", c.CreatedAt).Order("number").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return errors.New("warp_invalid")
		}
		for _, row := range rows {
			if row.Action != "" || row.Error != removedSlot {
				return errors.New("warp_invalid")
			}
		}
		if err := tx.Model(&rows[0]).Update("error", replaceSlot).Error; err != nil {
			return err
		}
		return enqueue(tx, client, profile, false)
	})
	if err == nil {
		Notify()
	}
	return err
}
