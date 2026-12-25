package database

import (
	"net/netip"
	"path/filepath"
	"slices"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database/model"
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

func TestIPExcessBackfillUsesOnlyAppliedDenialsForCurrentIdentity(t *testing.T) {
	if err := InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.Client{Id: 1, Name: "synthetic", CreatedAt: 100},
		&model.Client{Id: 2, Name: "synthetic-two", CreatedAt: 200},
		&model.Client{Id: 3, Name: "synthetic-old", CreatedAt: 300},
		&ipmodel.Event{ClientID: 1, CreatedAt: 100, At: 400, Code: "admission_changed", Denied: 1},
		&ipmodel.Event{ClientID: 1, CreatedAt: 100, At: 500, Code: "admission_changed", Denied: 2},
		&ipmodel.Event{ClientID: 1, CreatedAt: 100, At: 600, Code: "admission_changed"},
		&ipmodel.Event{ClientID: 2, CreatedAt: 200, At: 700, Code: "admission_changed", Denied: 1},
		&ipmodel.Event{ClientID: 3, CreatedAt: 30, At: 800, Code: "admission_changed", Denied: 1},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := backfillIPExcess(db); err != nil {
		t.Fatal(err)
	}
	var rows []ipmodel.Excess
	if err := db.Order("client_id").Find(&rows).Error; err != nil || len(rows) != 2 {
		t.Fatalf("backfill results: %+v, %v", rows, err)
	}
	if rows[0].ClientID != 1 || rows[0].LastExceededAt != 500 || rows[0].Active ||
		rows[1].ClientID != 2 || rows[1].LastExceededAt != 700 || !rows[1].Active {
		t.Fatal("last known denied addresses or release not preserved")
	}
	if err := db.Model(&ipmodel.Excess{}).Where("client_id = 1").Update("last_exceeded_at", 900).Error; err != nil {
		t.Fatal(err)
	}
	if err := backfillIPExcess(db); err != nil {
		t.Fatal(err)
	}
	var state ipmodel.Excess
	if err := db.First(&state, 1).Error; err != nil || state.LastExceededAt != 900 {
		t.Fatal("backfill overwrote durable state")
	}
}
