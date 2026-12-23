package database

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/database/suicompat"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func compatibilityFixture(t *testing.T) {
	t.Helper()
	folder := t.TempDir()
	t.Setenv("SUI_DB_FOLDER", folder)
	requireNodeTestSuccess(t, InitDB(filepath.Join(folder, "s-ui.db")))
	t.Cleanup(func() { pool, _ := db.DB(); pool.Close() })
	rows := []any{
		&model.Setting{Key: "version", Value: "1.6.8"},
		&model.Setting{Key: "secret", Value: "fixture-only-session-secret"},
		&model.Setting{Key: "config", Value: `{"dns":{"servers":[]},"route":{"rules":[]}}`},
		&model.Inbound{Id: 7, Type: "vless", Tag: "local", Enable: true, Options: json.RawMessage(`{"listen":"127.0.0.1","listen_port":24443}`)},
		&model.Client{Id: 9, Name: "fixture-client", Enable: true, Config: json.RawMessage(`{"vless":{"uuid":"00000000-0000-4000-8000-000000000001"},"extended_only":{"password":"fixture-extended-secret"}}`), Inbounds: json.RawMessage(`[7]`), Links: json.RawMessage(`[{"remark":"manual","type":"link","uri":"socks://fixture@example.com:1080"}]`), Up: 123, Down: 456, TotalUp: 1000, TotalDown: 2000, Volume: 100000, Group: "fixture-group", NodeGeneration: 42, OnlineAt: 12345},
		&model.Node{Name: "fixture-node", Config: json.RawMessage(`{}`)},
		&model.NodeDNSProfile{Name: "fixture-profile", Secret: "fixture-node-secret", Zones: json.RawMessage(`[]`)},
		&model.Stats{Resource: "node", Tag: "fixture-node", Traffic: 11},
		&model.Stats{Resource: "user", Tag: "fixture-client", Traffic: 12},
		&model.Changes{Key: "nodes", Obj: json.RawMessage(`{"password":"fixture-node-secret"}`)},
		&model.Changes{Key: "clients", Obj: json.RawMessage(`{"id":9,"name":"fixture-client","nodes":[1],"ip_control":{"limit":3},"remark":"kept"}`)},
	}
	for _, row := range rows {
		requireNodeTestSuccess(t, db.Create(row).Error)
	}
	requireNodeTestSuccess(t, db.Model(&model.Inbound{}).Where("id = ?", 7).Update("enable", false).Error)
}

func compatibleDownload(t *testing.T, exclude string) ([]byte, *CompatibilityReport) {
	t.Helper()
	body, report, err := GetCompatibleBackup(exclude, "", true)
	requireNodeTestSuccess(t, err)
	if body != nil || len(report.Errors) != 0 {
		t.Fatalf("preflight failed: %+v", report)
	}
	body, next, err := GetCompatibleBackup(exclude, report.Confirmation, false)
	requireNodeTestSuccess(t, err)
	if len(body) == 0 || next.Confirmation != report.Confirmation {
		t.Fatal("confirmed report did not produce the current backup")
	}
	return body, report
}

func TestCompatibleBackupProjectsStockSchemaAndPreservesValues(t *testing.T) {
	compatibilityFixture(t)
	body, report := compatibleDownload(t, "")
	if len(report.Omitted) == 0 {
		t.Fatal("omissions were not reported")
	}
	for _, secret := range []string{"fixture-node-secret", "fixture-extended-secret"} {
		if bytes.Contains(body, []byte(secret)) {
			t.Fatal("extension secret entered the stock backup")
		}
	}
	target := openBackup(t, body)
	var inbound suicompat.Inbound
	requireNodeTestSuccess(t, target.First(&inbound, 7).Error)
	if inbound.Enable {
		t.Fatal("export enabled a disabled inbound")
	}
	if target.Migrator().HasTable("nodes") || target.Migrator().HasTable("ip_control_settings") || target.Migrator().HasColumn(&suicompat.Client{}, "node_generation") {
		t.Fatal("extension schema entered the stock backup")
	}
	assertCompatibleClient(t, target)
	assertCompatibleHistory(t, target)
	var source model.Client
	requireNodeTestSuccess(t, db.First(&source, 9).Error)
	if source.NodeGeneration != 42 || !bytes.Contains(source.Config, []byte("extended_only")) {
		t.Fatal("export modified the running database")
	}
}

func TestCompatibleBackupPreservesTrustedProxies(t *testing.T) {
	// An explicit empty list must survive export. Dropping the row would
	// silently restore the target panel's default trust in loopback peers.
	for name, value := range map[string]string{"none": "", "named": "192.0.2.1/32,2001:db8::1/128"} {
		t.Run(name, func(t *testing.T) {
			compatibilityFixture(t)
			requireNodeTestSuccess(t, db.Create(&model.Setting{Key: "trustedProxies", Value: value}).Error)
			history, err := json.Marshal(map[string]string{"trustedProxies": value})
			requireNodeTestSuccess(t, err)
			requireNodeTestSuccess(t, db.Create(&model.Changes{Key: "settings", Obj: history}).Error)

			body, report := compatibleDownload(t, "")
			target := openBackup(t, body)
			if report.Version != suicompat.Version {
				t.Fatal("report does not match the frozen target")
			}
			for key, want := range map[string]string{"version": report.Version, "trustedProxies": value} {
				var setting suicompat.Setting
				requireNodeTestSuccess(t, target.Where("key = ?", key).First(&setting).Error)
				if setting.Value != want {
					t.Fatalf("unexpected exported value for %s", key)
				}
			}
			var change suicompat.Changes
			requireNodeTestSuccess(t, target.Where("key = ?", "settings").First(&change).Error)
			if !bytes.Equal(change.Obj, history) {
				t.Fatal("trusted proxy history changed")
			}
		})
	}
}

func assertCompatibleClient(t *testing.T, target *gorm.DB) {
	t.Helper()
	var client suicompat.Client
	requireNodeTestSuccess(t, target.First(&client, 9).Error)
	if client.Name != "fixture-client" || client.Up != 123 || client.Down != 456 || client.TotalUp != 1000 || client.Volume != 100000 || client.Group != "fixture-group" || client.OnlineAt != 12345 || string(client.Inbounds) != "[7]" || !bytes.Contains(client.Links, []byte("socks://fixture@example.com:1080")) {
		t.Fatal("supported client data changed")
	}
	if !bytes.Contains(client.Config, []byte("00000000-0000-4000-8000-000000000001")) || bytes.Contains(client.Config, []byte("extended_only")) {
		t.Fatal("credential projection changed supported data")
	}
}

func assertCompatibleHistory(t *testing.T, target *gorm.DB) {
	t.Helper()
	var stats []suicompat.Stats
	requireNodeTestSuccess(t, target.Find(&stats).Error)
	if len(stats) != 1 || stats[0].Resource != "user" || stats[0].Traffic != 12 {
		t.Fatal("statistics were not filtered by resource")
	}
	var history []suicompat.Changes
	requireNodeTestSuccess(t, target.Find(&history).Error)
	if len(history) != 1 || strings.Contains(string(history[0].Obj), "nodes") || strings.Contains(string(history[0].Obj), "ip_control") || !strings.Contains(string(history[0].Obj), "kept") {
		t.Fatal("client history retained extensions or lost stock fields")
	}
}

func TestCompatibleBackupRequiresCurrentConfirmation(t *testing.T) {
	compatibilityFixture(t)
	_, report, err := GetCompatibleBackup("stats,changes", "", true)
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, db.Create(&model.Node{Name: "later", Config: json.RawMessage(`{}`)}).Error)
	body, next, err := GetCompatibleBackup("stats,changes", report.Confirmation, false)
	requireNodeTestSuccess(t, err)
	if body != nil || next.Confirmation == report.Confirmation {
		t.Fatal("changed omissions bypassed review")
	}
	requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("id = ?", 9).Update("up", 999).Error)
	body, _, err = GetCompatibleBackup("stats,changes", next.Confirmation, false)
	requireNodeTestSuccess(t, err)
	var client suicompat.Client
	requireNodeTestSuccess(t, openBackup(t, body).First(&client, 9).Error)
	if client.Up != 999 {
		t.Fatal("export retained old accounting values")
	}
}

func TestCompatibleBackupReportsInvalidSettingsAndExternalFiles(t *testing.T) {
	compatibilityFixture(t)
	requireNodeTestSuccess(t, db.Create(&model.Tls{Name: "external", Server: json.RawMessage(`{"certificate_path":"/fixture/cert.pem","key_path":"/fixture/key.pem"}`), Client: json.RawMessage(`{}`)}).Error)
	requireNodeTestSuccess(t, db.Create(&model.Setting{Key: "secret", Value: "fixture-duplicate"}).Error)
	_, report, err := GetCompatibleBackup("stats,changes", "", true)
	requireNodeTestSuccess(t, err)
	if len(report.Errors) == 0 || len(report.Warnings) != 2 {
		t.Fatalf("missing diagnostics: %+v", report)
	}
	body, _, err := GetCompatibleBackup("stats,changes", report.Confirmation, false)
	requireNodeTestSuccess(t, err)
	if body != nil {
		t.Fatal("invalid database was exported")
	}
}

func TestOriginalBackupImportsWithoutProvisioningKey(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("SUI_DB_FOLDER", folder)
	livePath := filepath.Join(folder, "s-ui.db")
	requireNodeTestSuccess(t, InitDB(livePath))
	t.Cleanup(func() { pool, _ := db.DB(); pool.Close() })
	originalPath := filepath.Join(t.TempDir(), "original.db")
	original, err := gorm.Open(sqlite.Open(originalPath), &gorm.Config{Logger: gormlogger.Discard})
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, original.AutoMigrate(suicompat.Models()...))
	requireNodeTestSuccess(t, original.Create(&suicompat.Setting{Key: "version", Value: "1.6.8"}).Error)
	requireNodeTestSuccess(t, original.Create(&suicompat.Client{Id: 12, Name: "original-client", Config: json.RawMessage(`{"tuic":{"uuid":"00000000-0000-4000-8000-000000000012","password":"fixture-tuic"}}`), Inbounds: json.RawMessage(`[4]`), Up: 11, Down: 22}).Error)
	requireNodeTestSuccess(t, original.Create(&suicompat.Inbound{Id: 4, Type: "tuic", Tag: "original-tuic", Options: json.RawMessage(`{"listen_port":24443}`)}).Error)
	pool, err := original.DB()
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, pool.Close())
	file, err := os.Open(originalPath)
	requireNodeTestSuccess(t, err)
	defer file.Close()
	_, err = importDB(file)
	requireNodeTestSuccess(t, err)
	var client model.Client
	requireNodeTestSuccess(t, db.First(&client, 12).Error)
	if client.Name != "original-client" || client.Up != 11 || client.Down != 22 || string(client.Inbounds) != "[4]" || client.NodeGeneration != 0 {
		t.Fatal("import changed original client data")
	}
	var nodes int64
	requireNodeTestSuccess(t, db.Model(&model.Node{}).Count(&nodes).Error)
	if nodes != 0 {
		t.Fatal("original import created nodes")
	}
	if _, err := os.Stat(filepath.Join(folder, "node-provision.key")); !os.IsNotExist(err) {
		t.Fatal("original import required a node provisioning key")
	}
}

func TestCompatibleBackupRejectsUnsupportedTLSAndMissingAssignments(t *testing.T) {
	compatibilityFixture(t)
	requireNodeTestSuccess(t, db.Create(&model.Tls{Name: "unsupported", Server: json.RawMessage(`{"enabled":true,"extended_only":true}`), Client: json.RawMessage(`{}`)}).Error)
	requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("id = ?", 9).Update("inbounds", json.RawMessage(`[999]`)).Error)
	_, report, err := GetCompatibleBackup("stats,changes", "", true)
	requireNodeTestSuccess(t, err)
	found := map[string]bool{}
	for _, issue := range report.Errors {
		found[issue.Code] = true
	}
	if !found["unsupported_config"] || !found["missing_inbound"] {
		t.Fatalf("unsupported data was accepted: %+v", report.Errors)
	}
}

func TestCompatibleBackupReviewsClientsWithoutEnabledLocalInbound(t *testing.T) {
	compatibilityFixture(t)
	const field = "node_access_without_enabled_local_inbound"
	requireNodeTestSuccess(t, db.Create(&model.Inbound{Id: 8, Enable: true, Type: "vless", Tag: "enabled", Options: json.RawMessage(`{"listen":"127.0.0.1","listen_port":24444}`)}).Error)
	requireNodeTestSuccess(t, db.Create(&model.Node{Name: "second", Config: json.RawMessage(`{}`)}).Error)
	for _, row := range []model.Client{
		{Id: 10, Name: "remote", Inbounds: json.RawMessage(`[]`)},
		{Id: 11, Name: "mixed", Inbounds: json.RawMessage(`[7,8]`)},
		{Id: 12, Name: "revoked"},
		{Id: 13, Name: "unassigned"},
	} {
		requireNodeTestSuccess(t, db.Create(&row).Error)
	}
	for _, row := range []model.ClientNode{
		{ClientId: 9, NodeId: 1, Active: true},
		{ClientId: 10, NodeId: 1, Active: true},
		{ClientId: 10, NodeId: 2, Active: true},
		{ClientId: 11, NodeId: 1, Active: true},
		{ClientId: 12, NodeId: 1, Active: false},
	} {
		requireNodeTestSuccess(t, db.Create(&row).Error)
	}
	_, report, err := GetCompatibleBackup("", "", true)
	requireNodeTestSuccess(t, err)
	// Move both grants to another client. The number of omitted extension
	// rows stays the same, but the reviewed client list is no longer valid.
	requireNodeTestSuccess(t, db.Model(&model.ClientNode{}).Where("client_id = ?", 10).Update("client_id", 13).Error)
	body, next, err := GetCompatibleBackup("", report.Confirmation, false)
	requireNodeTestSuccess(t, err)
	if len(body) != 0 || next.Confirmation == report.Confirmation {
		t.Fatal("download accepted a changed set of affected clients")
	}
	check := func(r *CompatibilityReport, affected uint64) {
		t.Helper()
		var ids []uint64
		for _, issue := range r.Omitted {
			if issue.Field == field && issue.Table == "clients" && issue.Code == "extension" {
				ids = append(ids, issue.ID)
			}
		}
		if len(r.Errors) != 0 || len(ids) != 2 || !slices.Contains(ids, uint64(9)) || !slices.Contains(ids, affected) {
			t.Fatalf("unexpected client list %v, errors %v", ids, r.Errors)
		}
	}
	check(report, 10)
	check(next, 13)
	body, _, err = GetCompatibleBackup("", next.Confirmation, false)
	requireNodeTestSuccess(t, err)
	if len(body) == 0 {
		t.Fatal("reviewed omissions prevented an intentional export")
	}
}

func TestCompatibleBackupConfirmationCoversAdditionalClients(t *testing.T) {
	var affected []uint
	for id := uint(1); id <= 102; id++ {
		affected = append(affected, id)
	}
	var first, second CompatibilityReport
	requireNodeTestSuccess(t, confirmCompatibilityReport(&first, affected))
	if len(first.Omitted) != 101 || first.Omitted[99].ID != 100 || first.Omitted[100].ID != 0 || first.Omitted[100].Count != 2 {
		t.Fatal("missing bounded client summary")
	}
	affected[101]++
	requireNodeTestSuccess(t, confirmCompatibilityReport(&second, affected))
	if !slices.Equal(first.Omitted, second.Omitted) || first.Confirmation == second.Confirmation {
		t.Fatal("changes beyond the displayed list must also require review")
	}
}

func TestCompatibleRoundTripAfterClientChange(t *testing.T) {
	compatibilityFixture(t)
	requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("id = ?", 9).Updates(map[string]any{"up": 567, "down": 890, "remark": "before-export"}).Error)
	body, _ := compatibleDownload(t, "")
	original := openBackup(t, body)
	var client suicompat.Client
	requireNodeTestSuccess(t, original.First(&client, 9).Error)
	if client.Up != 567 || client.Down != 890 || client.Remark != "before-export" {
		t.Fatal("stale export")
	}
	// An administrator changes the client on the stock panel before returning.
	requireNodeTestSuccess(t, original.Model(&client).Update("remark", "after-export").Error)
	path := filepath.Join(t.TempDir(), "return.db")
	requireNodeTestSuccess(t, original.Exec("VACUUM INTO ?", path).Error)
	file, err := os.Open(path)
	requireNodeTestSuccess(t, err)
	defer file.Close()
	_, err = importDB(file)
	requireNodeTestSuccess(t, err)
	var restored model.Client
	requireNodeTestSuccess(t, db.First(&restored, 9).Error)
	if restored.Remark != "after-export" || restored.Up != 567 || restored.Down != 890 || string(restored.Inbounds) != "[7]" {
		t.Fatal("round trip lost client changes")
	}
}
