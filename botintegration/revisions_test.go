package botintegration

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"

	"github.com/alireza0/s-ui/botintegration/storage"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func nativeRevision(t *testing.T, db *gorm.DB, id string) int64 {
	t.Helper()
	var value model.BotClientRevision
	if err := db.First(&value, "subscription_id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	return value.Revision
}

func TestNativeRevisionAdvancesOnDesiredChangesButNotStatisticsOrReads(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	bound := bind(t, service, request)
	if nativeRevision(t, db, bound.ID) != 1 {
		t.Fatal("binding did not atomically enroll its initial revision")
	}
	for _, update := range []map[string]any{
		{"up": 9, "down": 4, "total_up": 100, "total_down": 200, "online_at": 110},
		{"desc": "changed mutable metadata", "remark": "operator remark"},
	} {
		if err := db.Model(&model.Client{}).Where("id=?", 1).Updates(update).Error; err != nil {
			t.Fatal(err)
		}
		if nativeRevision(t, db, bound.ID) != 1 {
			t.Fatal("statistics or unrelated presentation invalidated the access revision")
		}
	}
	if err := db.Model(&model.Client{}).Where("id=?", 1).Updates(map[string]any{"enable": true, "expiry": 200, "volume": 100}).Error; err != nil {
		t.Fatal(err)
	}
	if nativeRevision(t, db, bound.ID) != 2 {
		t.Fatal("one semantic native update did not advance exactly once")
	}
	for range 3 {
		if _, err := service.Subscription(context.Background(), credential.Token, request.CustomerRef, bound.ID); err != nil {
			t.Fatal(err)
		}
	}
	if nativeRevision(t, db, bound.ID) != 2 {
		t.Fatal("a read manufactured a revision")
	}
	for _, expiry := range []int{300, 200} {
		if err := db.Model(&model.Client{}).Where("id=?", 1).Update("expiry", expiry).Error; err != nil {
			t.Fatal(err)
		}
	}
	if nativeRevision(t, db, bound.ID) != 4 {
		t.Fatal("an unobserved change/revert was mistaken for unchanged state")
	}
}

func TestNativeRevisionGuardsAndRollbackPreserveTheConcurrencyFence(t *testing.T) {
	service, db, _, request := bindingFixture(t)
	bound := bind(t, service, request)
	for _, statement := range []string{
		"UPDATE bot_client_revisions SET revision=0", "UPDATE bot_client_revisions SET revision=3",
		"UPDATE bot_client_revisions SET revision=revision", "UPDATE bot_client_revisions SET subscription_id='other'",
		"DELETE FROM bot_client_revisions", "INSERT OR REPLACE INTO bot_client_revisions VALUES('" + bound.ID + "',1)",
		"INSERT INTO bot_client_revisions VALUES('bs_unknown',1)",
	} {
		if err := db.Exec(statement).Error; err == nil {
			t.Fatal("native revision guard accepted replacement, rewind or orphan history")
		}
	}
	injected := errors.New("synthetic transaction failure")
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.Client{}).Where("id=?", 1).Update("expiry", 200).Error; err != nil {
			return err
		}
		return injected
	})
	if !errors.Is(err, injected) || nativeRevision(t, db, bound.ID) != 1 {
		t.Fatal("rolled-back desired changes left a committed revision")
	}
	var client model.Client
	if err := db.First(&client, 1).Error; err != nil || client.Expiry != 0 {
		t.Fatal("rolled-back native client changed")
	}
}

func TestNativeRevisionTracksIndependentConcurrentAccessAndUsageWrites(t *testing.T) {
	service, db, _, request := bindingFixture(t)
	bound := bind(t, service, request)
	var group sync.WaitGroup
	failures := make(chan error, 8)
	for index := range 8 {
		statement := "UPDATE clients SET up=up+1 WHERE id=1"
		if index%2 == 0 {
			statement = "UPDATE clients SET expiry=expiry+1 WHERE id=1"
		}
		group.Go(func() { failures <- db.Exec(statement).Error })
	}
	group.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	var client model.Client
	if err := db.First(&client, 1).Error; err != nil || client.Expiry != 4 || client.Up != 4 || nativeRevision(t, db, bound.ID) != 5 {
		t.Fatal("concurrent native usage and access writes lost updates or manufactured conflicts")
	}
}

func TestMissingNativeRevisionFailsReadsAndWritesWithoutSilentReenrollment(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	bound := bind(t, service, request)
	if err := db.Exec("DROP TRIGGER bot_revision_keep").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM bot_client_revisions").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Subscription(context.Background(), credential.Token, request.CustomerRef, bound.ID); !errors.Is(err, ErrProjection) {
		t.Fatal("missing clock was hidden or silently initialized by a read")
	}
	if _, err := service.Subscriptions(context.Background(), credential.Token, request.CustomerRef, 20, ""); !errors.Is(err, ErrProjection) {
		t.Fatal("directory silently omitted an owned binding with missing revision")
	}
	if err := db.Model(&model.Client{}).Where("id=?", 1).Update("expiry", 200).Error; err == nil {
		t.Fatal("desired update proceeded without its concurrency fence")
	}
	if err := storage.ValidateRevisions(db); err == nil {
		t.Fatal("missing native revision passed integrity validation")
	}
}

func TestNativeRevisionOverflowDoesNotMutateTheDesiredClient(t *testing.T) {
	service, db, _, request := bindingFixture(t)
	bound := bind(t, service, request)
	if err := db.Exec("DROP TRIGGER bot_revision_identity").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.BotClientRevision{}).Where("subscription_id=?", bound.ID).Update("revision", int64(math.MaxInt64)).Error; err != nil {
		t.Fatal(err)
	}
	if err := storage.Initialize(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Client{}).Where("id=?", 1).Update("expiry", 200).Error; err == nil {
		t.Fatal("revision overflow did not stop the native mutation")
	}
	var client model.Client
	if err := db.First(&client, 1).Error; err != nil || client.Expiry != 0 || nativeRevision(t, db, bound.ID) != math.MaxInt64 {
		t.Fatal("overflow changed desired state or the last valid revision")
	}
}
