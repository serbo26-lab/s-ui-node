package database

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database/model"
)

// Exercise both rule tables through the native ZIP import, including the
// rollback path. A zero value passed to Create would use GORM's true default.
func TestFullBackupMigratedRuleFlags(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	requireNodeTestSuccess(t, InitDB(config.GetDBPath()))
	cleanupBackupDB(t)
	t.Cleanup(ImportSettled)
	requireNodeTestSuccess(t, db.Create(&model.Setting{Key: "version", Value: config.GetVersion()}).Error)

	seedLegacyBackupRules(t)
	before := backupRuleSnapshot(t)
	for _, rule := range before {
		if !rule.Enable {
			t.Fatal("migration disabled a legacy rule")
		}
	}
	requireNodeTestSuccess(t, db.Model(&model.RouteRule{}).Where("name = ?", "first").Update("enable", false).Error)
	requireNodeTestSuccess(t, db.Model(&model.DnsRule{}).Where("name = ?", "second").Update("enable", false).Error)
	want := backupRuleSnapshot(t)
	if want[0].Enable || !want[1].Enable || !want[2].Enable || want[3].Enable {
		t.Fatal("bad fixture: route and DNS need opposite enable flags")
	}
	body, err := GetFullBackup("")
	requireNodeTestSuccess(t, err)
	for _, table := range []string{"route_rules", "dns_rules"} {
		requireNodeTestSuccess(t, db.Table(table).Where("name IN ?", []string{"first", "second"}).Update("enable", true).Error)
	}
	if !reflect.DeepEqual(backupRuleSnapshot(t), before) {
		t.Fatal("live copy was not reset before import")
	}
	restore := func() {
		t.Helper()
		_, err := importDB(backupMemoryFile{bytes.NewReader(body)})
		requireNodeTestSuccess(t, err)
		if !reflect.DeepEqual(backupRuleSnapshot(t), want) {
			t.Fatal("native import changed route or DNS rules")
		}
	}
	restore()
	if !RevertImport() || !reflect.DeepEqual(backupRuleSnapshot(t), before) {
		t.Fatal("rollback did not restore both live rule tables")
	}
	restore()
	ImportSettled()
	if RevertImport() || !reflect.DeepEqual(backupRuleSnapshot(t), want) {
		t.Fatal("a completed import must survive a stale rollback")
	}
}

func seedLegacyBackupRules(t *testing.T) {
	t.Helper()
	// Reproduce the 1.7.0 schema for these two tables, with existing rows.
	tables := []string{"route_rules", "dns_rules"}
	for _, table := range tables {
		drop := "ALTER TABLE " + table + " DROP COLUMN enable"
		requireNodeTestSuccess(t, db.Exec(drop).Error)
		body := []byte(`{"action":"reject"}`)
		if table == "route_rules" {
			body = []byte(`{"action":"sniff"}`)
		}
		insert := "INSERT INTO " + table + " (name, position, rule) VALUES (?, ?, ?)"
		for i, name := range []string{"first", "second"} {
			requireNodeTestSuccess(t, db.Exec(insert, name, i+1, body).Error)
		}
	}
	requireNodeTestSuccess(t, initSchema(db))
}

func backupRuleSnapshot(t *testing.T) []model.RouteRule {
	t.Helper()
	var result []model.RouteRule
	for _, table := range []string{"route_rules", "dns_rules"} {
		// The two tables have identical columns. Include IDs, positions and
		// original JSON in the comparison, not just the number of enabled rows.
		var rows []model.RouteRule
		requireNodeTestSuccess(t, db.Table(table).Where("name IN ?", []string{"first", "second"}).Order("position").Find(&rows).Error)
		if len(rows) != 2 || rows[0].Name != "first" || rows[1].Name != "second" {
			t.Fatalf("unexpected order in %s", table)
		}
		result = append(result, rows...)
	}
	return result
}
