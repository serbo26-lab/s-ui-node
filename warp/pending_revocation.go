package warp

import (
	"context"
	"encoding/json"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// Move queued, revocable identities in the same transaction that removes the
// client. The independent key cannot be overwritten by reuse of a client ID
// or registration slot. No private tunnel keys or client data are retained.
func preservePendingRevocations(tx *gorm.DB, ids []uint) error {
	tx = tx.Session(&gorm.Session{Logger: logger.Discard})
	var rows []model.WarpRegistration
	if err := tx.Where("client_id IN ? AND action <> ''", ids).Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		var cred Credentials
		if json.Unmarshal(row.Data, &cred) != nil || cred.DeviceID == "" || cred.Token == "" {
			// Without a confirmed provider identity there is nothing we can
			// revoke. Preserve the existing ability to delete such clients.
			continue
		}
		pending := model.WarpPendingRevocation{
			ID: identityRevision(cred.DeviceID), DeviceID: cred.DeviceID,
			Token: cred.Token, RevokeAfter: row.RevokeAfter,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&pending).Error; err != nil {
			return err
		}
	}
	return nil
}

// A lost DELETE response (including deletion during an in-flight revoke) is
// harmless: the provider client confirms an already absent identity.
func runPendingRevocation(ctx context.Context, db *gorm.DB, revoke Revoke) (bool, error) {
	db = db.Session(&gorm.Session{Logger: logger.Discard})
	var row model.WarpPendingRevocation
	err := db.Where("revoke_after <= ?", time.Now().Unix()).Order("revoke_after, id").Limit(1).Find(&row).Error
	if err != nil || row.ID == "" {
		return false, err
	}
	err = revoke(ctx, row.DeviceID, row.Token)
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	return true, db.Transaction(func(tx *gorm.DB) error {
		return finishPendingRevocation(tx, &row, err)
	})
}

// The client can disappear while the original revocation request is in flight.
// Apply its result to the transferred record without touching a reused slot.
func finishTransferredRevocation(tx *gorm.DB, cred Credentials, result error) error {
	if cred.DeviceID == "" || cred.Token == "" {
		return nil
	}
	tx = tx.Session(&gorm.Session{Logger: logger.Discard})
	var row model.WarpPendingRevocation
	if err := tx.Where("id = ? AND token = ?", identityRevision(cred.DeviceID), cred.Token).Find(&row).Error; err != nil || row.ID == "" {
		return err
	}
	return finishPendingRevocation(tx, &row, result)
}

func finishPendingRevocation(tx *gorm.DB, row *model.WarpPendingRevocation, result error) error {
	if result == nil {
		return tx.Delete(row).Error
	}
	until, err := revocationDeadline(tx, result)
	if err != nil {
		return err
	}
	return tx.Model(row).Update("revoke_after", until).Error
}
