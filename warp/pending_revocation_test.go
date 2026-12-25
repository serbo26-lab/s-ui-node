package warp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func pendingRow(t *testing.T, db *gorm.DB, owner model.Client, slot uint, device string, after int64, action string) {
	t.Helper()
	data, err := json.Marshal(Credentials{DeviceID: device, Token: "fixture-token"})
	requireOK(t, err)
	requireOK(t, db.Create(&model.WarpRegistration{ClientID: owner.Id, OwnerCreated: owner.CreatedAt,
		ProfileID: 1, Number: slot, Data: data, Action: action, RevokeAfter: after}).Error)
}

func deleteWarpOwner(t *testing.T, db *gorm.DB, c model.Client) {
	t.Helper()
	requireOK(t, db.Transaction(func(tx *gorm.DB) error {
		if err := DeleteClients(tx, []uint{c.Id}); err != nil {
			return err
		}
		return tx.Delete(&c).Error
	}))
}

func readPending(t *testing.T, db *gorm.DB) model.WarpPendingRevocation {
	t.Helper()
	var row model.WarpPendingRevocation
	requireOK(t, db.First(&row).Error)
	return row
}

func TestDeletedClientPendingRevocationSurvivesRestart(t *testing.T) {
	db := testStore(t)
	owner := assigned(t, db, 1)
	after := time.Now().Add(time.Hour).Unix()
	pendingRow(t, db, owner, 1, "old-device", after, expireAction)
	deleteWarpOwner(t, db, owner)
	assertPendingIdentity(t, db, after)
	// Reopen the actual persisted SQLite file, not just a new worker object.
	var files []struct{ File string }
	requireOK(t, db.Raw("PRAGMA database_list").Scan(&files).Error)
	reopened, err := gorm.Open(sqlite.Open(files[0].File))
	requireOK(t, err)
	pool, err := reopened.DB()
	requireOK(t, err)
	t.Cleanup(func() { pool.Close() })
	assertPendingIdentity(t, reopened, after)
	verifyReusedClientRevocation(t, reopened, owner)
}

func assertPendingIdentity(t *testing.T, db *gorm.DB, after int64) {
	t.Helper()
	row := readPending(t, db)
	if row.DeviceID != "old-device" || row.Token != "fixture-token" || row.RevokeAfter != after {
		t.Fatal("pending identity or retry deadline changed")
	}
	var count int64
	requireOK(t, db.Model(&model.WarpRegistration{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("deleted client still has reusable registrations")
	}
}

func verifyReusedClientRevocation(t *testing.T, db *gorm.DB, old model.Client) {
	t.Helper()
	reused := model.Client{Id: old.Id, Name: "reused-client", CreatedAt: old.CreatedAt + 1, Enable: true}
	requireOK(t, db.Create(&reused).Error)
	pendingRow(t, db, reused, 1, "new-device", 0, "")
	requireOK(t, db.Model(&model.WarpPendingRevocation{}).Where("id = ?", identityRevision("old-device")).Update("revoke_after", 0).Error)
	worked, err := runRevocation(t.Context(), db, func(_ context.Context, device, token string) error {
		if device != "old-device" || token != "fixture-token" {
			t.Fatal("revoked wrong device")
		}
		return nil
	})
	requireOK(t, err)
	if !worked {
		t.Fatal("lost pending revoke")
	}
	var count int64
	requireOK(t, db.Model(&model.WarpPendingRevocation{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("completed revoke retained")
	}
	var row model.WarpRegistration
	requireOK(t, db.First(&row).Error)
	if row.OwnerCreated != reused.CreatedAt || row.Action != "" {
		t.Fatal("new owner's registration modified")
	}
}

func TestDeletedClientPendingRevocationRetries(t *testing.T) {
	db := testStore(t)
	owner := assigned(t, db, 1)
	pendingRow(t, db, owner, 1, "old-device", 0, replaceAction)
	deleteWarpOwner(t, db, owner)
	until := time.Now().Add(5 * time.Minute).Truncate(time.Second)
	worked, err := runRevocation(t.Context(), db, func(context.Context, string, string) error {
		return &RateLimitError{Until: until}
	})
	requireOK(t, err)
	if !worked || readPending(t, db).RevokeAfter != until.Unix() {
		t.Fatal("lost provider backoff")
	}
	if !errors.Is(providerBackoff(db), ErrRateLimited) {
		t.Fatal("global provider backoff ignored")
	}
	worked, err = runRevocation(t.Context(), db, func(context.Context, string, string) error {
		t.Fatal("retried before deadline")
		return nil
	})
	requireOK(t, err)
	if worked {
		t.Fatal("premature retry")
	}
}

func TestDeletedClientRevocationRollbackAndExpiry(t *testing.T) {
	db := testStore(t)
	owner := assigned(t, db, 1)
	requireOK(t, db.Model(&owner).Updates(map[string]any{"enable": false, "expiry": time.Now().Unix() - 1}).Error)
	pendingRow(t, db, owner, 1, "old-device", 0, "")
	abort := errors.New("rollback")
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := DeleteClients(tx, []uint{owner.Id}); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatal(err)
	}
	var count int64
	requireOK(t, db.Model(&model.WarpPendingRevocation{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("rollback left a revoke")
	}
	deleteWarpOwner(t, db, owner)
	assertPendingIdentity(t, db, 0)
}

func TestClientDeletionDuringProviderRevoke(t *testing.T) {
	db := testStore(t)
	owner := assigned(t, db, 1)
	pendingRow(t, db, owner, 1, "old-device", 0, expireAction)
	worked, err := runRevocation(t.Context(), db, func(context.Context, string, string) error {
		deleteWarpOwner(t, db, owner)
		return errors.New("provider offline")
	})
	requireOK(t, err)
	if !worked || readPending(t, db).DeviceID != "old-device" {
		t.Fatal("lost concurrent revocation")
	}
}

func TestClientDeletionDuringSuccessfulProviderRevoke(t *testing.T) {
	db := testStore(t)
	owner := assigned(t, db, 1)
	pendingRow(t, db, owner, 1, "old-device", 0, expireAction)
	worked, err := runRevocation(t.Context(), db, func(context.Context, string, string) error {
		deleteWarpOwner(t, db, owner)
		return nil
	})
	requireOK(t, err)
	var count int64
	requireOK(t, db.Model(&model.WarpPendingRevocation{}).Count(&count).Error)
	if !worked || count != 0 {
		t.Fatal("successful in-flight revoke left a pending record")
	}
}

func TestDeletedClientWithoutPendingRevocation(t *testing.T) {
	db := testStore(t)
	owner := assigned(t, db, 1)
	pendingRow(t, db, owner, 1, "active-device", 0, "")
	pendingRow(t, db, owner, 2, "", 0, expireAction)
	deleteWarpOwner(t, db, owner)
	var count int64
	requireOK(t, db.Model(&model.WarpPendingRevocation{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("queued active or unknown identity")
	}
}
