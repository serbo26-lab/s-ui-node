package database

import (
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

// Rules stored by 1.7.0, before the enable column existed, must come out on:
// off, they would leave the server without its routing after the update. #1389
func TestEnableColumnDefaultsExistingRulesOn(t *testing.T) {
	initBackupSource(t)
	for _, table := range []string{"route_rules", "dns_rules"} {
		if err := db.Exec("ALTER TABLE " + table + " DROP COLUMN enable").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("INSERT INTO " + table + " (name, position, rule) VALUES ('old', 0, x'7b7d')").Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := initSchema(db); err != nil {
		t.Fatal(err)
	}
	var routeRule model.RouteRule
	var dnsRule model.DnsRule
	if err := db.First(&routeRule).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&dnsRule).Error; err != nil {
		t.Fatal(err)
	}
	if !routeRule.Enable || !dnsRule.Enable {
		t.Errorf("route rule on: %v, DNS rule on: %v", routeRule.Enable, dnsRule.Enable)
	}
}

// A backup carries whether a rule is on.
func TestBackupKeepsDisabledRulesDisabled(t *testing.T) {
	initBackupSource(t)
	for _, name := range []string{"on", "off"} {
		if err := db.Create(&model.RouteRule{Name: name, Rule: []byte(`{}`)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.RouteRule{}).Where("name = ?", "off").Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	contents, err := GetDb("")
	if err != nil {
		t.Fatal(err)
	}
	restored := openBackup(t, contents)
	for name, want := range map[string]bool{"on": true, "off": false} {
		var rule model.RouteRule
		if err := restored.Where("name = ?", name).First(&rule).Error; err != nil {
			t.Fatal(err)
		}
		if rule.Enable != want {
			t.Errorf("rule %q: enable is %v in the backup", name, rule.Enable)
		}
	}
}

// The original panel also defaults new rules to enabled. The compatibility
// export must preserve explicit false values for both types of rule.
func TestCompatibleBackupPreservesDisabledRules(t *testing.T) {
	compatibilityFixture(t)
	for _, row := range []any{
		&model.RouteRule{Name: "route", Rule: []byte(`{"action":"sniff"}`)},
		&model.DnsRule{Name: "dns", Rule: []byte(`{"action":"reject"}`)},
	} {
		requireNodeTestSuccess(t, db.Create(row).Error)
		requireNodeTestSuccess(t, db.Model(row).Update("enable", false).Error)
	}
	body, _ := compatibleDownload(t, "")
	restored := openBackup(t, body)
	for _, table := range []string{"route_rules", "dns_rules"} {
		var disabled int64
		requireNodeTestSuccess(t, restored.Table(table).Where("enable = ?", false).Count(&disabled).Error)
		if disabled != 1 {
			t.Errorf("%s: expected one disabled rule in compatibility export, got %d", table, disabled)
		}
	}
}
