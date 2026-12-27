package migration

import (
	"bytes"
	"encoding/json"
	"log"
	"reflect"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const oldPanelVersion = "1.6.11"
const validRouting = `{"dns":{"servers":[{"type":"local","tag":"primary"}],"rules":[{"server":"primary"}]},"route":{"rules":[{"action":"sniff"}]}}`

func addOldSettings(t *testing.T, db *gorm.DB, configs ...string) {
	t.Helper()
	rows := []model.Setting{{Key: "version", Value: oldPanelVersion}}
	for _, config := range configs {
		rows = append(rows, model.Setting{Key: "config", Value: config})
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
}

func settingsSnapshot(t *testing.T, db *gorm.DB) []model.Setting {
	t.Helper()
	var rows []model.Setting
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func refuseMigration(t *testing.T, db *gorm.DB, want string) {
	t.Helper()
	before := settingsSnapshot(t, db)
	err := Migrate(db)
	if err == nil {
		t.Fatal("migration committed ambiguous data")
	}
	if !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "PRIVATE_MARKER") {
		t.Fatal("diagnostic missing its location or contains private data")
	}
	if !reflect.DeepEqual(before, settingsSnapshot(t, db)) {
		t.Fatal("settings changed after failure")
	}
}

func checkNoRoutingTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, table := range []string{"route_rules", "dns_rules", "dns_servers"} {
		if db.Migrator().HasTable(table) {
			t.Errorf("rolled-back migration left %s", table)
		}
	}
}

func checkRoutingCounts(t *testing.T, db *gorm.DB, servers, dns, routes int64) {
	t.Helper()
	for table, want := range map[string]int64{"dns_servers": servers, "dns_rules": dns, "route_rules": routes} {
		var n int64
		if err := db.Table(table).Count(&n).Error; err != nil || n != want {
			t.Fatalf("%s: count %d want %d, err=%v", table, n, want, err)
		}
	}
}

func TestMigrationRejectsPartialRouting(t *testing.T) {
	for _, tc := range []struct{ name, config, where string }{
		{"mixed", `{"dns":{"servers":[{"type":"local","tag":"primary"},"old-dns"]},"route":{"rules":[{"action":"sniff"}]}}`, "dns.servers[1]"},
		{"dns", `{"dns":"invalid","route":{"rules":[{"action":"sniff"}]}}`, "config.dns"},
		{"route", `{"route":42,"dns":{"servers":[{"type":"local"}]}}`, "config.route"},
		{"syntax", `{"dns":`, "config"},
		{"root", `["PRIVATE_MARKER"]`, "config"},
		{"duplicateKey", `{"dns":{},"d\u006es":{"rules":[]}}`, "config"},
		{"servers", `{"dns":{"servers":"PRIVATE_MARKER"}}`, "dns.servers"},
		{"dnsRules", `{"dns":{"rules":true}}`, "dns.rules"},
		{"routeRules", `{"route":{"rules":{"action":"sniff"}}}`, "route.rules"},
		{"nullServer", `{"dns":{"servers":[null]}}`, "dns.servers[0]"},
		{"emptyServer", `{"dns":{"servers":[{}]}}`, "dns.servers[0]"},
		{"wrongTag", `{"dns":{"servers":[{"tag":7,"type":"local"}]}}`, "dns.servers[0]"},
		{"wrongType", `{"dns":{"servers":[{"type":false}]}}`, "dns.servers[0]"},
		{"wrongID", `{"dns":{"servers":[{"type":"udp","id":"PRIVATE_MARKER"}]}}`, "dns.servers[0]"},
		{"nullRule", `{"route":{"rules":[null]}}`, "route.rules[0]"},
		{"dnsRule", `{"dns":{"rules":[{"server":"a"},false]}}`, "dns.rules[1]"},
		{"duplicateTag", `{"dns":{"servers":[{"type":"local","tag":"PRIVATE_MARKER"},{"type":"udp","tag":"PRIVATE_MARKER"}]}}`, "dns.servers[1]"},
		{"implicitCollision", `{"dns":{"servers":[{"type":"local","tag":"1"},{"type":"udp"}]}}`, "dns.servers[1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openTestDB(t)
			addOldSettings(t, db, tc.config)
			refuseMigration(t, db, tc.where)
			checkNoRoutingTables(t, db)
		})
	}
}

func TestMigrationConflictingConfigs(t *testing.T) {
	for _, version := range []string{"1.5.2", oldPanelVersion, "1.6.12"} {
		t.Run(version, func(t *testing.T) {
			db := openTestDB(t)
			addOldSettings(t, db, validRouting, `{"dns":{"servers":[{"type":"udp","tag":"secondary","server":"192.0.2.1"}]}}`)
			execMigrationSQL(t, db, "UPDATE settings SET value=? WHERE key='version'", version)
			refuseMigration(t, db, "config")
			checkNoRoutingTables(t, db)
		})
	}
}

func execMigrationSQL(t *testing.T, db *gorm.DB, stmt string, args ...any) {
	t.Helper()
	if err := db.Exec(stmt, args...).Error; err != nil {
		t.Fatal(err)
	}
}

func TestRetryAfterRoutingRepair(t *testing.T) {
	db := openTestDB(t)
	addOldSettings(t, db, `{"dns":"PRIVATE_MARKER","route":{"rules":[{}]}}`)
	if err := db.AutoMigrate(&model.Service{}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"api", "ccm", "ocm"} {
		execMigrationSQL(t, db, "INSERT INTO services(type,tag,options) VALUES (?,?,?)", kind, kind, []byte(`{}`))
	}
	for range 2 {
		refuseMigration(t, db, "config.dns")
		checkNoRoutingTables(t, db)
		var count int64
		if err := db.Raw("SELECT count(*) FROM services WHERE options = ?", []byte(`{}`)).Scan(&count).Error; err != nil || count != 3 {
			t.Fatal("1.6.12 service changes survived rollback")
		}
	}
	execMigrationSQL(t, db, "UPDATE settings SET value=? WHERE key='config'", validRouting)
	checkRepairedServices(t, db)
}

func checkRepairedServices(t *testing.T, db *gorm.DB) {
	t.Helper()
	var first string
	for range 2 {
		if err := Migrate(db); err != nil {
			t.Fatal(err)
		}
		checkRoutingCounts(t, db, 1, 1, 1)
		version, _, err := readSetting(db, "version")
		if err != nil || version != config.GetVersion() {
			t.Fatal("wrong version after retry")
		}
		var services []model.Service
		if db.Find(&services).Error != nil || len(services) != 1 || services[0].Type != "api" {
			t.Fatal("unexpected services after retry")
		}
		var data struct{ Secret string }
		if json.Unmarshal(services[0].Options, &data) != nil || len(data.Secret) != apiSecretLength {
			t.Fatal("missing service secret")
		}
		if first != "" && first != data.Secret {
			t.Fatal("secret regenerated on reopen")
		}
		first = data.Secret
	}
}

func TestMigrationKeepsEarlierRowsOnFailure(t *testing.T) {
	db := openTestDB(t)
	addOldSettings(t, db, validRouting)
	if err := db.AutoMigrate(&model.RouteRule{}, &model.DnsRule{}, &model.DnsServer{}); err != nil {
		t.Fatal(err)
	}
	execMigrationSQL(t, db, "INSERT INTO route_rules(name,position,rule) VALUES ('operator',5,?)", []byte(`{"action":"reject"}`))
	execMigrationSQL(t, db, "INSERT INTO dns_servers(type,tag,options) VALUES ('udp','primary',?)", []byte(`{"server":"192.0.2.1"}`))
	refuseMigration(t, db, "dns.servers[0]")
	checkRoutingCounts(t, db, 1, 0, 1)
	execMigrationSQL(t, db, "UPDATE dns_servers SET tag='separate'")
	execMigrationSQL(t, db, `CREATE TRIGGER stop_version BEFORE UPDATE OF value ON settings WHEN old.key='version' BEGIN SELECT RAISE(ABORT,'stopped'); END`)
	refuseMigration(t, db, "version")
	checkRoutingCounts(t, db, 1, 0, 1)
	var previous model.RouteRule
	if db.First(&previous).Error != nil || previous.Position != 5 || previous.Name != "operator" {
		t.Fatal("existing rule moved after rollback")
	}
	execMigrationSQL(t, db, "DROP TRIGGER stop_version")
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	checkRoutingCounts(t, db, 2, 1, 2)
	if db.First(&previous).Error != nil || previous.Position != 6 {
		t.Fatal("existing rule order changed")
	}
}

func TestMigrationKeepsLegacyDNSAndRepeatedSettings(t *testing.T) {
	db := openTestDB(t)
	const old = `{"dns":{"servers":[{"address":"local"},{"type":"local","tag":"same"},{"tag":"same","type":"local"}],"rules":null,"final":"0"},"route":{"rules":[{"outbound":"direct","extra":9007199254740993}]},"experimental":{"custom":true}}`
	addOldSettings(t, db, old, old)
	for range 2 {
		if err := Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	checkRoutingCounts(t, db, 2, 0, 1)
	rows := settingsSnapshot(t, db)
	if len(rows) != 3 || rows[1].Value != rows[2].Value || !strings.Contains(rows[1].Value, "custom") {
		t.Fatal("lost duplicate settings or unrelated fields")
	}
	var server model.DnsServer
	if db.Where("tag = ?", "0").First(&server).Error != nil || !strings.Contains(string(server.Options), "address") {
		t.Fatal("lost legacy address")
	}
	var rule model.RouteRule
	if db.First(&rule).Error != nil || !strings.Contains(string(rule.Rule), "9007199254740993") {
		t.Fatal("rule precision changed")
	}
}

func TestMigrationRefusesUnreadableAPIOptions(t *testing.T) {
	for _, options := range []string{`{"secret":17}`, `{"secret":"PRIVATE_MARKER","secret":""}`, `{`} {
		db := openTestDB(t)
		addOldSettings(t, db, validRouting)
		if err := db.AutoMigrate(&model.Service{}); err != nil {
			t.Fatal(err)
		}
		execMigrationSQL(t, db, "INSERT INTO services(type,tag,options) VALUES ('api','PRIVATE_MARKER',?)", []byte(options))
		refuseMigration(t, db, "api")
		var current model.Service
		if db.First(&current).Error != nil || string(current.Options) != options {
			t.Fatal("invalid options changed")
		}
	}
}

func TestIncompleteMigrationWritesRollback(t *testing.T) {
	for _, tc := range []struct{ name, trigger, want string }{
		{"version", "BEFORE UPDATE ON settings WHEN old.key='version'", "version"},
		{"config", "BEFORE UPDATE ON settings WHEN old.key='config'", "config"},
		{"server", "BEFORE INSERT ON dns_servers", "not inserted"},
		{"rule", "BEFORE INSERT ON dns_rules", "not inserted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openTestDB(t)
			addOldSettings(t, db, validRouting)
			if err := db.AutoMigrate(&model.RouteRule{}, &model.DnsRule{}, &model.DnsServer{}); err != nil {
				t.Fatal(err)
			}
			execMigrationSQL(t, db, "CREATE TRIGGER partial "+tc.trigger+" BEGIN SELECT RAISE(IGNORE); END")
			refuseMigration(t, db, tc.want)
			checkRoutingCounts(t, db, 0, 0, 0)
			execMigrationSQL(t, db, "DROP TRIGGER partial")
			if err := Migrate(db); err != nil {
				t.Fatal(err)
			}
			checkRoutingCounts(t, db, 1, 1, 1)
		})
	}
}

// A failing UPDATE normally causes GORM to log its expanded SQL.
func TestMigrationDoesNotLogSettings(t *testing.T) {
	db := openTestDB(t)
	addOldSettings(t, db, `{"private":"PRIVATE_MARKER","route":{"rules":[{}]}}`)
	execMigrationSQL(t, db, `CREATE TRIGGER blocked BEFORE UPDATE ON settings WHEN old.key='config' BEGIN SELECT RAISE(ABORT,'stopped'); END`)
	var logBytes bytes.Buffer
	trace := logger.New(log.New(&logBytes, "", 0), logger.Config{LogLevel: logger.Info})
	err := Migrate(db.Session(&gorm.Session{Logger: trace}))
	if err == nil || strings.Contains(logBytes.String()+err.Error(), "PRIVATE_MARKER") {
		t.Fatal("failed write not detected or config leaked to logs")
	}
	checkNoRoutingTables(t, db)
}

func TestMigrationAcceptsNullSectionsAndNoLists(t *testing.T) {
	for _, config := range []string{`{}`, `null`, `{"route":null,"dns":{"servers":null}}`} {
		db := openTestDB(t)
		addOldSettings(t, db, config)
		if err := Migrate(db); err != nil {
			t.Fatal(err)
		}
		checkRoutingCounts(t, db, 0, 0, 0)
		if rawConfig(t, db) != config {
			t.Fatal("empty config changed")
		}
	}
}
