package database

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"

	"github.com/alireza0/s-ui/database/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// A row in every table the schema describes, so a dropped table shows up as a
// missing row rather than as an empty database nobody notices until a restore.
func seedEveryTable(t *testing.T) {
	t.Helper()

	rows := []any{
		&model.PersonalWGProfile{ClientID: 1, Name: "demo", Revision: "fixture", Sealed: []byte("fixture-ciphertext")},
		&model.WarpProfile{Tag: "example", Options: json.RawMessage(`{}`)},
		&model.WarpProviderState{ID: 1, FixedCount: 2, RetryAfter: 123456},
		&model.WarpAssignment{ClientID: 1, ProfileID: 1, Cursor: 1, Slot: 2},
		&model.WarpRegistration{ClientID: 1, ProfileID: 1, Number: 1, Data: json.RawMessage(`{"test":true}`)},
		&model.WarpPendingRevocation{ID: "fixture", DeviceID: "deleted-device", Token: "fixture-token", RevokeAfter: 123456},
		&model.WarpChain{ProfileID: 1, NodeID: 1},
		&model.WarpInboundChain{ProfileID: 1, InboundID: 1},
		&ipmodel.Settings{ID: 1, Revision: 1, ActivitySeconds: 60, TransitionSeconds: 120},
		&ipmodel.GroupRule{Group: "group", Limit: 4},
		&ipmodel.ClientRule{ClientID: 1, CreatedAt: 0, Limit: 5},
		&ipmodel.Excess{ClientID: 1, CreatedAt: 100, LastExceededAt: 123, Active: true},
		&ipmodel.Event{At: 1, Code: "configuration_changed"},
		&model.SubscriptionFetch{ClientID: 1, Format: model.SubscriptionClash, CreatedAt: 0, LastFetchedAt: 123},
		// The settings table used to be filled in by the per-migration flags
		// the old InitDB wrote; migrations record the version instead, and
		// that is what a live database carries here.
		&model.Setting{Key: "version", Value: "1.6.2"},
		&model.Tls{Name: "cert", Server: json.RawMessage(`{"enabled":true}`), Client: json.RawMessage(`{}`)},
		&model.Inbound{Type: "vless", Tag: "in-1", Options: json.RawMessage(`{}`), OutJson: json.RawMessage(`{}`)},
		&model.Outbound{Type: "direct", Tag: "out-1", Options: json.RawMessage(`{}`)},
		&model.Service{Type: "derp", Tag: "svc-1", Options: json.RawMessage(`{}`)},
		&model.Endpoint{Type: "wireguard", Tag: "ep-1", Options: json.RawMessage(`{}`)},
		&model.RouteRule{Name: "sniff", Rule: json.RawMessage(`{"action":"sniff"}`)},
		&model.DnsServer{Type: "local", Tag: "local", Options: json.RawMessage(`{}`)},
		&model.DnsRule{Name: "ads", Rule: json.RawMessage(`{"domain":["ads.example"],"action":"reject"}`)},
		&model.Tokens{UserId: 1, Token: "a-token", Desc: "for the test", Expiry: 0},
		&model.Stats{DateTime: 1, Resource: "user", Tag: "someone", Direction: true, Traffic: 42},
		&model.Client{Name: "someone", Enable: true, Config: json.RawMessage(`{}`), Inbounds: json.RawMessage(`[]`), Links: json.RawMessage(`[]`)},
		&model.Changes{DateTime: 1, Actor: "admin", Key: "clients", Action: "new", Obj: json.RawMessage(`"someone"`)},
		&model.NodeTemplate{Name: "node-template", Config: json.RawMessage(`{}`)},
		&model.NodeTemplateMember{TemplateId: 1, InboundId: 2, Position: 0},
		&model.Node{Name: "node", Enable: true, TemplateId: 1, Address: "https://node.example:16443", LinkAddress: "node.example", ControlKey: "backup-only-secret"},
		&model.NodeInbound{NodeId: 1, Tag: "node-in", Type: "vless", Enable: true, Options: json.RawMessage(`{}`)},
		&model.NodeInstallation{NodeId: 1, PrivateKey: "fixture-encrypted-key", Domain: "node.example.com"},
		&model.NodeJob{Id: "fixture-job", NodeId: 1, State: "complete", Events: json.RawMessage(`[]`)},
		&model.ClientNode{ClientId: 1, NodeId: 1, Active: true, Generation: 3},
		&model.NodeGroup{NodeId: 1, Group: "example-group"},
		&model.NodeClientTraffic{NodeId: 1, ClientId: 1, Ledger: "11111111-1111-4111-8111-111111111111", Up: 10, Down: 20},
		&model.NodeTemplateVersion{TemplateId: 1, Version: 1, SchemaVersion: 1, Digest: "fixture-digest", Payload: json.RawMessage(`{"schema_version":1,"config":{},"entries":[]}`)},
		&model.NodeOverride{NodeId: 1, ConnectionKey: "fixture-entry", Path: "/tls/server_name", Operation: "set", Source: json.RawMessage(`{"kind":"node_parameter","name":"primary_domain"}`)},
		&model.NodeGeneratedMaterial{NodeId: 1, ConnectionKey: "fixture-entry", Purpose: "reality_private_key", EncryptedValue: "fixture-ciphertext"},
		&model.NodeTask{NodeId: 1, Kind: "access", Generation: 7, State: "queued"},
		&model.NodeDeployment{NodeId: 1, Revision: 1, Snapshot: json.RawMessage(`{"fixture":"spec"}`)},
		&model.NodePortReservation{NodeId: 1, ConnectionKey: "fixture-entry", Host: "node.example", Network: "tcp", Port: 20000},
		&model.NodeDNSProfile{Name: "fixture", Provider: "cloudflare", AuthType: "token", Zones: json.RawMessage(`[]`), Secret: "fixture-encrypted-dns"},
		&model.NodeDomainBinding{NodeId: 1, Mode: "manual", FQDN: "node.example", Generation: 1},
		&model.NodeDNSRecord{NodeId: 1, ProfileId: 1, ZoneId: "fixture", Name: "node.example", Type: "A", Content: "192.0.2.1", Owner: "fixture-owner"},
		&model.NodeCertificateBinding{NodeId: 1, Mode: "provided", Generation: 1, Material: "fixture-encrypted-certificate", Metadata: json.RawMessage(`{}`)},
		&model.NodeCertificateVersion{NodeId: 1, Version: 1, DomainGeneration: 1, Bundle: "fixture-encrypted-bundle", Metadata: json.RawMessage(`{}`)},
		&model.NodeAccessState{NodeId: 1, DesiredRevision: 2, AppliedRevision: 1, DesiredSnapshot: json.RawMessage(`{"fixture":"latest-access"}`), AppliedSnapshot: json.RawMessage(`{"fixture":"applied-access"}`)},
		&model.NodeAddressPool{NodeId: 1, Version: 2, PublishedIP: "192.0.2.1", CertificateIP: "192.0.2.1", Method: "sequential", IntervalSeconds: 60, PendingId: 1},
		&model.NodeAddress{NodeId: 1, IP: "192.0.2.1", Rotate: true},
		&model.NodeAddressChange{Id: 1, NodeId: 1, RequestKey: "fixture-request", TargetIP: "192.0.2.2", State: "pending"},
		&model.NodeAddressInventory{NodeId: 1, Addresses: json.RawMessage(`[{"ip":"192.0.2.1","interface":"fixture","up":true}]`)},
		&model.Session{Token: "a-session", Username: "admin", Expiry: 1},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seeding %T: %v", row, err)
		}
	}
}

func initBackupSource(t *testing.T) {
	t.Helper()
	requireNodeTestSuccess(t, InitDB(filepath.Join(t.TempDir(), "test.db")))
	sqlDB, err := db.DB()
	requireNodeTestSuccess(t, err)
	t.Cleanup(func() { requireNodeTestSuccess(t, sqlDB.Close()) })
}

// Import can replace the connection pool. Close the active one before
// testing removes its temporary database directory.
func cleanupBackupDB(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		pool, err := db.DB()
		requireNodeTestSuccess(t, err)
		requireNodeTestSuccess(t, pool.Close())
	})
}

func openBackup(t *testing.T, contents []byte) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "restored.db")
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatalf("opening the backup: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, e := restored.DB(); e == nil {
			_ = sqlDB.Close()
		}
	})
	return restored
}

func TestNodeChartBackupPreservesCursorWithoutLeakingPendingHistory(t *testing.T) {
	initBackupSource(t)
	cursor := model.NodeClientTraffic{NodeId: 1, ClientId: 1, Ledger: "ledger", Up: 45, Down: 25, ChartAt: 600, ChartTag: "sample", ChartUp: 15, ChartDown: 8}
	requireNodeTestSuccess(t, db.Create(&cursor).Error)
	for _, exclude := range []string{"stats", ""} {
		body, err := GetDb(exclude)
		requireNodeTestSuccess(t, err)
		restored := openBackup(t, body)
		var got model.NodeClientTraffic
		requireNodeTestSuccess(t, restored.First(&got).Error)
		want := cursor
		if exclude == "stats" {
			want.ChartAt, want.ChartTag, want.ChartUp, want.ChartDown = 0, "", 0, 0
		}
		if got != want {
			t.Fatalf("excluded %q: got %+v", exclude, got)
		}
		requireNodeTestSuccess(t, restored.Transaction(FlushNodeCharts))
		requireNodeTestSuccess(t, restored.Transaction(FlushNodeCharts))
		var rows []model.Stats
		requireNodeTestSuccess(t, restored.Order("direction").Find(&rows).Error)
		if exclude == "stats" && len(rows) != 0 || exclude == "" && (len(rows) != 2 || rows[0].Traffic != 8 || rows[1].Traffic != 15) {
			t.Fatalf("unexpected restored history: %+v", rows)
		}
	}
}

// The schema drift: InitDB migrated eleven models while GetDb backed up nine,
// so services and API tokens were absent from every backup.
func TestBackupCarriesEveryTable(t *testing.T) {
	initBackupSource(t)
	seedEveryTable(t)

	contents, err := GetDb("")
	if err != nil {
		t.Fatalf("GetDb: %v", err)
	}
	restored := openBackup(t, contents)
	var policy model.WarpProviderState
	if err := restored.First(&policy, 1).Error; err != nil || policy.FixedCount != 2 || policy.RetryAfter != 123456 {
		t.Fatalf("WARP registration policy or provider pause lost in backup: %v", err)
	}

	for _, table := range schema() {
		var live, backed int64
		if err := db.Table(table.name).Count(&live).Error; err != nil {
			t.Fatalf("counting live %s: %v", table.name, err)
		}
		if err := restored.Table(table.name).Count(&backed).Error; err != nil {
			t.Errorf("table %q is missing from the backup: %v", table.name, err)
			continue
		}
		if live == 0 {
			t.Errorf("table %q had no rows to back up; the fixture needs one", table.name)
		}
		// A session is a login to this panel. Whoever reads a backup that
		// held one would be handed that login along with it.
		if table.copyRows == nil {
			if backed != 0 {
				t.Errorf("table %q is not part of a backup, yet the backup has %d of its rows", table.name, backed)
			}
			continue
		}
		if backed != live {
			t.Errorf("table %q: backup has %d rows, live database has %d", table.name, backed, live)
		}
	}
}

// The enable column defaults to true and gorm's Create puts a column default
// where a struct holds the zero value, so a disabled inbound was written to the
// backup as enabled and the core started it again after a restore.
func TestBackupKeepsDisabledInboundsDisabled(t *testing.T) {
	initBackupSource(t)
	for _, tag := range []string{"in-on", "in-off"} {
		if err := db.Create(&model.Inbound{Type: "mixed", Tag: tag, Enable: true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.Inbound{}).Where("tag = ?", "in-off").Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}

	contents, err := GetDb("")
	if err != nil {
		t.Fatalf("GetDb: %v", err)
	}
	restored := openBackup(t, contents)

	for tag, want := range map[string]bool{"in-on": true, "in-off": false} {
		var inbound model.Inbound
		if err := restored.Where("tag = ?", tag).First(&inbound).Error; err != nil {
			t.Fatalf("reading %s from the backup: %v", tag, err)
		}
		if inbound.Enable != want {
			t.Errorf("inbound %q: enable is %v in the backup, %v in the live database", tag, inbound.Enable, want)
		}
	}
}

// exclude must skip exactly the named tables and nothing else.
func TestBackupExcludesOnlyWhatWasAsked(t *testing.T) {
	initBackupSource(t)
	seedEveryTable(t)

	contents, err := GetDb("stats,changes")
	if err != nil {
		t.Fatalf("GetDb: %v", err)
	}
	restored := openBackup(t, contents)

	for _, name := range []string{"stats", "changes"} {
		var count int64
		if err := restored.Table(name).Count(&count).Error; err != nil {
			t.Errorf("excluded table %q should still exist but be empty: %v", name, err)
			continue
		}
		if count != 0 {
			t.Errorf("excluded table %q still holds %d rows", name, count)
		}
	}

	// Everything not named must survive.
	for _, name := range []string{"clients", "inbounds", "services", "tokens"} {
		var count int64
		if err := restored.Table(name).Count(&count).Error; err != nil {
			t.Errorf("counting %s: %v", name, err)
			continue
		}
		if count == 0 {
			t.Errorf("table %q was dropped even though it was not excluded", name)
		}
	}
}

// The temp path used the layout "20060102-200203", a typo for "150405", so
// every call in a period rendered the same name and two downloads collided.
func TestBackupsDoNotShareATempFile(t *testing.T) {
	initBackupSource(t)
	seedEveryTable(t)

	first, err := GetDb("")
	if err != nil {
		t.Fatalf("first GetDb: %v", err)
	}
	second, err := GetDb("")
	if err != nil {
		t.Fatalf("second GetDb: %v", err)
	}
	if len(first) == 0 || len(second) == 0 {
		t.Fatalf("a backup came back empty: %d and %d bytes", len(first), len(second))
	}

	// A shared temp file leaves one of them truncated or gone.
	for i, contents := range [][]byte{first, second} {
		restored := openBackup(t, contents)
		var count int64
		if err := restored.Table("clients").Count(&count).Error; err != nil {
			t.Errorf("backup %d is not a usable database: %v", i+1, err)
			continue
		}
		if count == 0 {
			t.Errorf("backup %d lost its clients", i+1)
		}
	}
}

func TestBackupCleansUpAfterItself(t *testing.T) {
	path, _ := nodeBackupFixture(t)
	dir := filepath.Dir(path)
	// The executable may live under a read-only mount. A missing directory
	// also catches attempts to write there when the test runs as root.
	unavailable := filepath.Join(t.TempDir(), "absent")
	args := os.Args
	os.Args = []string{filepath.Join(unavailable, "s-ui")}
	t.Cleanup(func() { os.Args = args })
	before := backupDirectoryEntries(t, dir)
	for _, format := range []string{"sqlite", "zip", "compatible"} {
		t.Run(format, func(t *testing.T) {
			var restored *gorm.DB
			switch format {
			case "sqlite":
				body, err := GetDb("")
				requireNodeTestSuccess(t, err)
				restored = openBackup(t, body)
			case "zip":
				body, err := GetFullBackup("")
				requireNodeTestSuccess(t, err)
				restored = openNodeArchive(t, body)
			case "compatible":
				body, _ := compatibleDownload(t, "")
				restored = openBackup(t, body)
			}
			var count int64
			requireNodeTestSuccess(t, restored.Table("users").Count(&count).Error)
			if count == 0 {
				t.Fatal("missing users in export")
			}
			if after := backupDirectoryEntries(t, dir); !slices.Equal(after, before) {
				t.Fatalf("export changed database directory entries: %q, want %q", after, before)
			}
			if _, err := os.Stat(unavailable); !os.IsNotExist(err) {
				t.Fatal("export created the executable directory")
			}
		})
	}
}

func backupDirectoryEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	requireNodeTestSuccess(t, err)
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}

func TestBackupWithoutClientsOmitsWarpCredentials(t *testing.T) {
	initBackupSource(t)
	seedEveryTable(t)
	contents, err := GetDb("clients")
	if err != nil {
		t.Fatal(err)
	}
	restored := openBackup(t, contents)
	for table, want := range map[string]int64{"warp_profiles": 1, "warp_chains": 1, "warp_assignments": 0, "warp_registrations": 0, "warp_pending_revocations": 0, "ip_control_excess": 0, "subscription_fetches": 0} {
		var count int64
		if err := restored.Table(table).Count(&count).Error; err != nil || count != want {
			t.Errorf("%s count=%d, want %d: %v", table, count, want, err)
		}
	}
}

func TestBackupKeepsPendingWarpRevocationWithoutClients(t *testing.T) {
	initBackupSource(t)
	row := model.WarpPendingRevocation{ID: "fixture", DeviceID: "deleted-device", Token: "fixture-token", RevokeAfter: 123456}
	requireNodeTestSuccess(t, db.Create(&row).Error)
	contents, err := GetDb("")
	requireNodeTestSuccess(t, err)
	restored := openBackup(t, contents)
	var got model.WarpPendingRevocation
	requireNodeTestSuccess(t, restored.First(&got).Error)
	if got != row {
		t.Fatal("pending revoke lost in backup without clients")
	}
	contents, err = GetDb("warp_registrations")
	requireNodeTestSuccess(t, err)
	restored = openBackup(t, contents)
	var count int64
	requireNodeTestSuccess(t, restored.Model(&model.WarpPendingRevocation{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("excluded WARP credentials were included in backup")
	}
}
