package database

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

// The previous binding schema deliberately has no public label or revision table.
type earlierBotBinding struct {
	ID            string `gorm:"primaryKey"`
	IntegrationID string `gorm:"not null;index:idx_bot_owner,priority:1"`
	CustomerRef   string `gorm:"not null;index:idx_bot_owner,priority:2"`
	ClientID      *uint  `gorm:"uniqueIndex"`
	ProfileID     string `gorm:"not null"`
	Kind          string `gorm:"not null;check:kind IN ('paid','trial')"`
	CreatedAt     int64  `gorm:"not null;autoCreateTime:false;check:created_at > 0"`
	RevokedAt     *int64
	RetiredAt     *int64 `gorm:"check:(client_id IS NULL) = (retired_at IS NOT NULL)"`
}

func (earlierBotBinding) TableName() string { return "bot_subscription_bindings" }

func earlierBindingFixture(t *testing.T) (*gorm.DB, botintegration.IssuedCredential, model.Client) {
	t.Helper()
	if err := OpenDB(filepath.Join(t.TempDir(), "earlier.db")); err != nil {
		t.Fatal(err)
	}
	store := db
	pool, err := store.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	for _, entry := range schema() {
		if entry.name != "bot_subscription_bindings" && entry.name != "bot_client_revisions" {
			if err := store.AutoMigrate(entry.model); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := store.AutoMigrate(&earlierBotBinding{}); err != nil {
		t.Fatal(err)
	}
	client := model.Client{Id: 7, Name: "synthetic-native-secret", Group: "Exact Group", Enable: true,
		Up: 100, Down: 200, Volume: 1000, Expiry: 200,
		Config: json.RawMessage(`{"uuid":"synthetic-credential"}`), Links: json.RawMessage(`[]`), Inbounds: json.RawMessage(`[]`)}
	if err := store.Create(&client).Error; err != nil {
		t.Fatal(err)
	}
	service := botintegration.New(store)
	credential, err := service.Issue(context.Background(), "", []string{"Exact Group"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := service.Profiles(context.Background(), credential.Token, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	row := earlierBotBinding{ID: "bs_earlier", IntegrationID: credential.IntegrationID, CustomerRef: "customer-one",
		ClientID: &client.Id, ProfileID: profiles.Items[0].ID, Kind: "paid", CreatedAt: 1}
	if err := store.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(`CREATE TRIGGER bot_binding_keep_history BEFORE DELETE ON bot_subscription_bindings
	  BEGIN SELECT RAISE(ABORT,'binding history is immutable'); END`).Error; err != nil {
		t.Fatal(err)
	}
	return store, credential, client
}

func TestBotRevisionUpgradePreservesExistingBindingAndNativeClient(t *testing.T) {
	store, credential, before := earlierBindingFixture(t)
	if err := initializeSchema(store); err != nil {
		t.Fatal(err)
	}
	var after model.Client
	if err := store.First(&after, before.Id).Error; err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("revision introduction changed native credentials, links, counters or access")
	}
	value, err := botintegration.New(store).Subscription(context.Background(), credential.Token, "customer-one", "bs_earlier")
	if err != nil || value.Revision != 1 || value.DisplayName != "Exact Group" {
		t.Fatal("earlier binding did not receive one initial revision and group-label fallback")
	}
	if err := store.Model(&model.Client{}).Where("id=?", before.Id).Update("expiry", 300).Error; err != nil {
		t.Fatal(err)
	}
	if err := initializeSchema(store); err != nil {
		t.Fatal(err)
	}
	value, err = botintegration.New(store).Subscription(context.Background(), credential.Token, "customer-one", "bs_earlier")
	if err != nil || value.Revision != 2 {
		t.Fatal("a second startup reset a previously issued revision")
	}
}

func TestBotRevisionUpgradeRollsBackSchemaAndBackfillBeforeRetry(t *testing.T) {
	store, credential, _ := earlierBindingFixture(t)
	injected := errors.New("synthetic post-backfill failure")
	if err := store.Callback().Raw().After("gorm:raw").Register("reject_revision_upgrade", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "INSERT INTO bot_client_revisions(subscription_id, revision)") && tx.Error == nil {
			_ = tx.AddError(injected)
		}
	}); err != nil {
		t.Fatal(err)
	}
	err := initializeSchema(store)
	if !errors.Is(err, injected) || store.Migrator().HasTable(&model.BotClientRevision{}) || store.Migrator().HasColumn(&earlierBotBinding{}, "label") {
		t.Fatal("failed revision introduction retained a partial table, column or backfill")
	}
	if err := store.Callback().Raw().Remove("reject_revision_upgrade"); err != nil {
		t.Fatal(err)
	}
	if err := initializeSchema(store); err != nil {
		t.Fatal(err)
	}
	value, err := botintegration.New(store).Subscription(context.Background(), credential.Token, "customer-one", "bs_earlier")
	if err != nil || value.Revision != 1 {
		t.Fatal("retry after rolled-back introduction lost the original binding")
	}
}

func TestExistingBotRevisionHistoryCannotBeSilentlyRecreated(t *testing.T) {
	store, _, _ := earlierBindingFixture(t)
	if err := initializeSchema(store); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec("DROP TRIGGER bot_revision_keep").Error; err != nil {
		t.Fatal(err)
	}
	if err := store.Exec("DELETE FROM bot_client_revisions").Error; err != nil {
		t.Fatal(err)
	}
	if err := initializeSchema(store); err == nil {
		t.Fatal("startup re-created a lost concurrency fence with a reused initial value")
	}
	var count int64
	if err := store.Model(&model.BotClientRevision{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("failed startup silently manufactured replacement history")
	}
}
