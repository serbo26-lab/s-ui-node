package database

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database/model"
)

func TestImportRejectsIncompatibleVersionBeforeReplacement(t *testing.T) {
	for _, tc := range []struct {
		name    string
		export  func(string) ([]byte, error)
		version string
		cause   string
	}{
		{"future-db", GetDb, "99.0.0", "newer panel"},
		{"future-zip", GetFullBackup, "99.0.0", "newer panel"},
		{"malformed", GetDb, "1.6.11.7", "invalid database"},
		{"unsupported-schema", GetDb, config.GetVersion(), "initialising imported db"},
		// A 1.2 migration requires a config row, absent from this fixture.
		{"failed-migration", GetFullBackup, "1.2", "migration to 1.3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node, key := nodeBackupStateFixture(t)
			version := db.Model(&model.Setting{}).Where("key = ?", "version")
			requireNodeTestSuccess(t, version.Update("value", tc.version).Error)
			archive, err := tc.export("")
			requireNodeTestSuccess(t, err)
			if tc.name == "unsupported-schema" {
				// SQLite integrity and the version number alone cannot guarantee
				// an existing table has the columns needed by schema migration.
				copyDB := openBackup(t, archive)
				requireNodeTestSuccess(t, copyDB.Exec("ALTER TABLE stats RENAME COLUMN resource TO unsupported").Error)
				path := filepath.Join(t.TempDir(), "candidate.db")
				requireNodeTestSuccess(t, copyDB.Exec("VACUUM INTO ?", path).Error)
				archive, err = os.ReadFile(path)
				requireNodeTestSuccess(t, err)
			}
			requireNodeTestSuccess(t, version.Update("value", config.GetVersion()).Error)
			requireNodeTestSuccess(t, db.Model(&node).Update("settings_version", 53).Error)
			checkRejectedImport(t, archive, key, node.Id, tc.cause)
		})
	}
}

func checkRejectedImport(t *testing.T, archive, key []byte, nodeID uint, cause string) {
	t.Helper()
	before := db
	path := config.GetDBPath()
	keyPath := filepath.Join(filepath.Dir(path), backupKeyName)
	oldKeyFile, err := os.Stat(keyPath)
	requireNodeTestSuccess(t, err)
	original, err := os.Stat(path)
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, os.WriteFile(path+".temp-journal", []byte("abandoned"), 0600))
	_, err = importDB(backupMemoryFile{bytes.NewReader(archive)})
	if err == nil || !strings.Contains(err.Error(), cause) {
		t.Fatalf("want error containing %q, got %v", cause, err)
	}
	after, err := os.Stat(path)
	requireNodeTestSuccess(t, err)
	if !os.SameFile(original, after) || db != before {
		t.Fatal("live database replaced or reopened during rejection")
	}
	var got model.Node
	requireNodeTestSuccess(t, db.First(&got, nodeID).Error)
	if got.SettingsVersion != 53 {
		t.Fatal("lost node settings after rejected import")
	}
	keyFile, err := os.Stat(keyPath)
	requireNodeTestSuccess(t, err)
	current, err := os.ReadFile(keyPath)
	requireNodeTestSuccess(t, err)
	if !bytes.Equal(key, current) || !os.SameFile(oldKeyFile, keyFile) {
		t.Fatal("changed node key after rejected import")
	}
	for _, suffix := range []string{".temp", ".temp-journal", ".temp-wal", ".temp-shm"} {
		if _, err = os.Stat(path + suffix); !os.IsNotExist(err) {
			t.Fatalf("staging file %s survived rejection", suffix)
		}
	}
}

func TestImportLegacyDatabaseWithoutVersion(t *testing.T) {
	t.Run("empty", func(t *testing.T) { checkLegacyImport(t, false) })
	t.Run("with-client", func(t *testing.T) { checkLegacyImport(t, true) })
}

func checkLegacyImport(t *testing.T, populated bool) {
	node, _ := nodeBackupStateFixture(t)
	requireNodeTestSuccess(t, db.Delete(&model.Setting{}, "key = ?", "version").Error)
	requireNodeTestSuccess(t, db.Create(&model.Setting{Key: "config", Value: "{}"}).Error)
	if populated {
		requireNodeTestSuccess(t, db.Create(&model.Inbound{Id: 7, Type: "vless", Tag: "legacy", Options: json.RawMessage(`{}`)}).Error)
		requireNodeTestSuccess(t, db.Create(&model.Client{Id: 5, Name: "legacy", Inbounds: json.RawMessage(`["legacy"]`), Config: json.RawMessage(`{}`), Links: json.RawMessage(`[]`)}).Error)
	}
	archive, err := GetDb("")
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, db.Model(&node).Update("settings_version", 53).Error)
	_, err = importDB(backupMemoryFile{bytes.NewReader(archive)})
	requireNodeTestSuccess(t, err)
	checkRestoredNodeBackup(t, node)
	if populated {
		var client model.Client
		requireNodeTestSuccess(t, db.First(&client, 5).Error)
		if string(client.Inbounds) != "[7]" || client.Name != "legacy" {
			t.Fatal("legacy client or inbound assignment lost")
		}
	}
	if settingValues(t, "version")["version"] != config.GetVersion() {
		t.Fatal("legacy database not upgraded")
	}
}

func TestImportPreservesLiveWALDuringConcurrentRead(t *testing.T) {
	node, key := nodeBackupStateFixture(t)
	archive, err := GetFullBackup("")
	requireNodeTestSuccess(t, err)
	pool, err := db.DB()
	requireNodeTestSuccess(t, err)
	pool.SetMaxOpenConns(1)
	requireNodeTestSuccess(t, db.Exec("PRAGMA busy_timeout=50").Error)
	reader, err := sql.Open("sqlite3", config.GetDBPath()+"?mode=ro")
	requireNodeTestSuccess(t, err)
	defer reader.Close()
	tx, err := reader.Begin()
	requireNodeTestSuccess(t, err)
	defer tx.Rollback()
	var original uint64
	requireNodeTestSuccess(t, tx.QueryRow("SELECT settings_version FROM nodes WHERE id=?", node.Id).Scan(&original))
	requireNodeTestSuccess(t, db.Model(&node).Update("settings_version", 53).Error)
	checkRejectedImport(t, archive, key, node.Id, "checkpoint")
	requireNodeTestSuccess(t, tx.Rollback())
	requireNodeTestSuccess(t, reader.Close())
	_, err = importDB(backupMemoryFile{bytes.NewReader(archive)})
	requireNodeTestSuccess(t, err)
	checkRestoredNodeBackup(t, node)
}

func TestImportCancelsRecoveryWhenWriterCommitsAfterCheckpoint(t *testing.T) {
	node, key := nodeBackupStateFixture(t)
	body, err := GetDb("")
	requireNodeTestSuccess(t, err)
	files, err := openRestoreFiles(config.GetDBPath())
	requireNodeTestSuccess(t, err)
	defer files.root.Close()
	requireNodeTestSuccess(t, files.stageDatabase(backupMemoryFile{bytes.NewReader(body)}))
	defer files.discardStagedDatabase()
	journal := backupPairJournal{Version: 1, Fallback: files.database + ".backup-late"}
	requireNodeTestSuccess(t, files.prepareRecovery(&journal, key, true))
	writer, err := sql.Open("sqlite3", config.GetDBPath()+"?mode=rw")
	requireNodeTestSuccess(t, err)
	defer writer.Close()
	_, err = writer.Exec("UPDATE nodes SET settings_version=193 WHERE id=?", node.Id)
	requireNodeTestSuccess(t, err)
	err = files.moveCurrentDatabase(journal, true)
	if err == nil || !strings.Contains(err.Error(), "changed after restore checkpoint") {
		t.Fatalf("unexpected result with concurrent writer: %v", err)
	}
	for _, name := range []string{files.journalName(), journal.Fallback, journal.Fallback + ".key"} {
		if _, err := files.root.Lstat(name); !os.IsNotExist(err) {
			t.Fatalf("unexpected file after cancellation: %s", name)
		}
	}
	var saved model.Node
	requireNodeTestSuccess(t, db.First(&saved, node.Id).Error)
	if saved.SettingsVersion != 193 {
		t.Fatal("late write lost")
	}
}

func TestImportRejectsAmbiguousRoutingBeforeReplacement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		export func(string) ([]byte, error)
	}{{"sqlite", GetDb}, {"full", GetFullBackup}} {
		t.Run(tc.name, func(t *testing.T) {
			node, key := nodeBackupStateFixture(t)
			version := db.Model(&model.Setting{}).Where("key = ?", "version")
			requireNodeTestSuccess(t, version.Update("value", "1.6.11").Error)
			bad := model.Setting{Key: "config", Value: `{"dns":{"servers":[{"type":"local"},"bad"]},"route":{"rules":[{"action":"sniff"}]}}`}
			requireNodeTestSuccess(t, db.Create(&bad).Error)
			archive, err := tc.export("")
			requireNodeTestSuccess(t, err)
			requireNodeTestSuccess(t, db.Delete(&bad).Error)
			requireNodeTestSuccess(t, version.Update("value", config.GetVersion()).Error)
			requireNodeTestSuccess(t, db.Model(&node).Update("settings_version", 53).Error)
			checkRejectedImport(t, archive, key, node.Id, "dns.servers[1]")
		})
	}
}
