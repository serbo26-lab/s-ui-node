package database

import (
	"net/netip"
	"path/filepath"
	"slices"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func TestStandardBackupContainsCurrentIPPolicies(t *testing.T) {
	if err := InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	rows := []any{
		&ipmodel.Settings{ID: 1, Revision: 7, Enabled: true, DefaultLimit: 3, ActivitySeconds: 60, TransitionSeconds: 120, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}},
		&ipmodel.GroupRule{Group: "group", Limit: 4},
		&ipmodel.ClientRule{ClientID: 1, CreatedAt: 100, Limit: 5},
		&ipmodel.Excess{ClientID: 1, CreatedAt: 100, LastExceededAt: 123, Active: true},
		&ipmodel.Event{At: 100, Code: "configuration_changed"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&ipmodel.ClientRule{}).Where("client_id = 1").Update("limit", 6).Error; err != nil {
		t.Fatal(err)
	}
	contents, err := GetDb("stats,changes")
	if err != nil {
		t.Fatal(err)
	}
	restored := openBackup(t, contents)
	checkIPControlBackup(t, restored)
}

func checkIPControlBackup(t *testing.T, restored *gorm.DB) {
	t.Helper()
	var settings ipmodel.Settings
	var policy ipmodel.ClientRule
	var excess ipmodel.Excess
	if err := restored.First(&excess, 1).Error; err != nil || excess.LastExceededAt != 123 || !excess.Active {
		t.Fatal("last confirmed excess missing from backup")
	}
	if err := restored.First(&settings, 1).Error; err != nil || settings.Revision != 7 || !settings.Enabled || settings.DefaultLimit != 3 {
		t.Fatal("settings missing from ordinary backup")
	}
	if !slices.Equal(settings.TrustedProxies, []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}) {
		t.Fatal("trusted proxy prefixes changed in ordinary backup")
	}
	if err := restored.First(&policy, 1).Error; err != nil || policy.Limit != 6 {
		t.Fatal("ordinary backup used stale client policy")
	}
	for _, table := range ipControlSchema() {
		var count int64
		if err := restored.Table(table.name).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("backup table %s: %d, %v", table.name, count, err)
		}
	}
}

func TestIPExcessUpgradeDoesNotGuessHistoricalConfirmation(t *testing.T) {
	if err := InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.Client{Id: 1, Name: "synthetic", CreatedAt: 100},
		&ipmodel.Event{ClientID: 1, CreatedAt: 100, At: 400, Code: "admission_changed", Denied: 1},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Recreate the legacy layout without the new bounded per-client table.
	if err := db.Migrator().DropTable(&ipmodel.Excess{}); err != nil {
		t.Fatal(err)
	}
	if err := initSchema(db); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&ipmodel.Excess{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("legacy admission change was promoted to a confirmed excess")
	}
}
