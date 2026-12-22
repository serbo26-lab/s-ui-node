package database

import (
	"archive/zip"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database/model"
)

func backupFixtureSeal(t *testing.T, key []byte) string {
	t.Helper()
	block, err := aes.NewCipher(key)
	requireNodeTestSuccess(t, err)
	aead, err := cipher.NewGCM(block)
	requireNodeTestSuccess(t, err)
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte("fixture-secret"), []byte("s-ui-node-provision-v1")))
}
func nodeBackupFixture(t *testing.T) (string, []byte) {
	t.Helper()
	folder := t.TempDir()
	t.Setenv("SUI_DB_FOLDER", folder)
	path := filepath.Join(folder, "s-ui.db")
	requireNodeTestSuccess(t, InitDB(path))
	t.Cleanup(func() { pool, _ := db.DB(); pool.Close() })
	key := bytes.Repeat([]byte{0x31}, 32)
	requireNodeTestSuccess(t, os.WriteFile(filepath.Join(folder, "node-provision.key"), key, 0600))
	requireNodeTestSuccess(t, db.Create(&model.NodeDNSProfile{Name: "Fixture", AuthType: "token", Zones: json.RawMessage(`[]`), Secret: backupFixtureSeal(t, key)}).Error)
	return path, key
}

func TestFullBackupCarriesCorrectKeyAndRejectsMissingOrWrongKey(t *testing.T) {
	path, key := nodeBackupFixture(t)
	if _, err := GetFullBackup("client_nodes"); err == nil {
		t.Fatal("incomplete node export called full backup")
	}
	archive, err := GetFullBackup("stats,changes")
	requireNodeTestSuccess(t, err)
	body, restoredKey, err := readFullBackup(bytes.NewReader(archive), int64(len(archive)))
	if err != nil || !bytes.Equal(restoredKey, key) {
		t.Fatal("archive roundtrip", err)
	}
	if err = validateBackupBytes(body, bytes.Repeat([]byte{0x32}, 32)); err == nil {
		t.Fatal("wrong key accepted")
	}
	if err = os.Remove(filepath.Join(filepath.Dir(path), "node-provision.key")); err != nil {
		t.Fatal(err)
	}
	if _, err = ImportDB(backupMemoryFile{bytes.NewReader(body)}); err == nil {
		t.Fatal("DB-only import silently lost encrypted node state")
	}
	if _, err = os.Stat(filepath.Join(filepath.Dir(path), "node-provision.key")); !os.IsNotExist(err) {
		t.Fatal("missing key regenerated")
	}
	var count int64
	if err = db.Model(&model.NodeDNSProfile{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("rejected import damaged current DB", err)
	}
}

func TestFullBackupValidatesAllSecretsAndArchiveNames(t *testing.T) {
	_, key := nodeBackupFixture(t)
	requireNodeTestSuccess(t, db.Create(&model.NodeJob{Id: "fixture-job", Plan: "not-a-valid-cipher"}).Error)
	if _, err := GetFullBackup(""); err == nil {
		t.Fatal("later cipher column corruption missed")
	}
	db.Delete(&model.NodeJob{}, "id = ?", "fixture-job")
	archive, err := GetFullBackup("")
	requireNodeTestSuccess(t, err)
	dbBody, _, err := readFullBackup(bytes.NewReader(archive), int64(len(archive)))
	requireNodeTestSuccess(t, err)
	for _, name := range []string{"../panel.db", "nested/panel.db", "node-provision.key"} {
		var out bytes.Buffer
		z := zip.NewWriter(&out)
		w, _ := z.Create(name)
		w.Write(append(key, 'x'))
		z.Close()
		if _, _, err := readFullBackup(bytes.NewReader(out.Bytes()), int64(out.Len())); err == nil {
			t.Fatal("invalid archive member accepted", name)
		}
	}
	if len(dbBody) == 0 {
		t.Fatal("empty DB")
	}
}

func TestBackupPreservesDeletedIDHighWater(t *testing.T) {
	_, _ = nodeBackupFixture(t)
	high := model.Client{Id: 9000, Name: "deleted", Config: json.RawMessage(`{}`)}
	requireNodeTestSuccess(t, db.Create(&high).Error)
	requireNodeTestSuccess(t, db.Delete(&high).Error)
	contents, err := GetDb("")
	requireNodeTestSuccess(t, err)
	restored := openBackup(t, contents)
	next := model.Client{Name: "new", Config: json.RawMessage(`{}`)}
	if err = restored.Create(&next).Error; err != nil {
		t.Fatal(err)
	}
	if next.Id <= 9000 {
		t.Fatal("backup reused a deleted identity")
	}
}

func TestInterruptedDBKeyPairRestoresOldPairBeforeOpen(t *testing.T) {
	path, key := nodeBackupFixture(t)
	pool, _ := db.DB()
	pool.Close()
	files, err := openRestoreFiles(path)
	requireNodeTestSuccess(t, err)
	defer files.root.Close()
	fallback := files.database + ".backup-fixture"
	requireNodeTestSuccess(t, files.root.Rename(files.database, fallback))
	requireNodeTestSuccess(t, files.writePrivate(backupKeyName, bytes.Repeat([]byte{0x32}, 32)))
	requireNodeTestSuccess(t, os.WriteFile(path, []byte("interrupted replacement"), 0600))
	requireNodeTestSuccess(t, files.writeJournal(backupPairJournal{Version: 1, Fallback: fallback, OldKey: true}))
	if err := OpenDB(path); !os.IsNotExist(err) {
		t.Fatalf("want recovery to stop on missing saved key, got %v", err)
	}
	if _, err := files.root.Stat(fallback); err != nil {
		t.Fatal("failed recovery consumed the saved database", err)
	}
	requireNodeTestSuccess(t, files.writePrivate(fallback+".key", key))
	requireNodeTestSuccess(t, InitDB(path))
	restored, err := os.ReadFile(filepath.Join(filepath.Dir(path), "node-provision.key"))
	if err != nil || !bytes.Equal(restored, key) {
		t.Fatal("key pair not restored", err)
	}
	if err = validateNodeBackupKey(path, key); err != nil {
		t.Fatal(err)
	}
	if _, err = files.root.Stat(files.journalName()); !os.IsNotExist(err) {
		t.Fatal("rollback journal not completed")
	}
}

func TestReadyPairWithWrongKeyFailsClosed(t *testing.T) {
	path, key := nodeBackupFixture(t)
	pool, _ := db.DB()
	pool.Close()
	files, err := openRestoreFiles(path)
	requireNodeTestSuccess(t, err)
	defer files.root.Close()
	requireNodeTestSuccess(t, files.writeJournal(backupPairJournal{Version: 1, Fallback: files.database + ".backup-fixture", OldKey: true, Ready: true}))
	requireNodeTestSuccess(t, files.writePrivate(backupKeyName, bytes.Repeat([]byte{0x32}, 32)))
	if err := OpenDB(path); err == nil {
		t.Fatal("opened mismatched ready pair")
	}
	requireNodeTestSuccess(t, files.writePrivate(backupKeyName, key))
	requireNodeTestSuccess(t, InitDB(path))
}

func TestRestoreLegacySQLiteAndFullArchive(t *testing.T) {
	for _, format := range []string{"sqlite", "zip"} {
		t.Run(format, func(t *testing.T) {
			checkRestoredBackupFormat(t, format)
		})
	}
}

func checkRestoredBackupFormat(t *testing.T, format string) {
	t.Helper()
	path, key := nodeBackupFixture(t)
	keyPath := filepath.Join(filepath.Dir(path), backupKeyName)
	version := config.GetVersion()
	if format == "sqlite" {
		version = "1.6.7"
		requireNodeTestSuccess(t, db.Delete(&model.NodeDNSProfile{}, "name = ?", "Fixture").Error)
		requireNodeTestSuccess(t, os.Remove(keyPath))
	}
	requireNodeTestSuccess(t, db.Create(&model.Setting{Key: "version", Value: version}).Error)
	item := model.Client{Name: "backup-fixture", Config: json.RawMessage(`{}`)}
	requireNodeTestSuccess(t, db.Create(&item).Error)
	getBackup := GetDb
	if format == "zip" {
		getBackup = GetFullBackup
	}
	body, err := getBackup("")
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, db.Delete(&item).Error)
	if format == "zip" {
		requireNodeTestSuccess(t, os.WriteFile(keyPath, bytes.Repeat([]byte{0x32}, 32), 0600))
	}
	if _, err := importDB(backupMemoryFile{bytes.NewReader(body)}); err != nil {
		t.Fatal(err)
	}
	var restored model.Client
	if err := db.First(&restored, item.Id).Error; err != nil || restored.Name != item.Name {
		t.Fatalf("restored client: %v", err)
	}
	if format == "zip" {
		actual, err := os.ReadFile(keyPath)
		if err != nil || !bytes.Equal(actual, key) {
			t.Fatal("restored key does not match the backup", err)
		}
	}
}

// A restart can fail after a full archive has already replaced both files.
// The imported routing tables and provisioning key must roll back together.
func TestRevertFullBackupPreservesNodeKeyAndRouting(t *testing.T) {
	path, sourceKey := nodeBackupFixture(t)
	t.Cleanup(ImportSettled)
	requireNodeTestSuccess(t, db.Create(&model.Setting{Key: "version", Value: "1.6.11"}).Error)
	requireNodeTestSuccess(t, db.Create(&model.Setting{Key: "config", Value: `{"route":{"rules":[{"action":"sniff"},{"action":"reject"}]},"dns":{"servers":[{"type":"local","tag":"imported"}],"rules":[{"domain":"example.invalid","server":"imported"}]}}`}).Error)
	archive, err := GetFullBackup("")
	requireNodeTestSuccess(t, err)
	liveKey := bytes.Repeat([]byte{0x32}, 32)
	keyPath := filepath.Join(filepath.Dir(path), backupKeyName)
	requireNodeTestSuccess(t, os.WriteFile(keyPath, liveKey, 0600))
	requireNodeTestSuccess(t, db.Model(&model.NodeDNSProfile{}).Where("name=?", "Fixture").UpdateColumn("secret", backupFixtureSeal(t, liveKey)).Error)
	requireNodeTestSuccess(t, db.Model(&model.Setting{}).Where("key=?", "version").UpdateColumn("value", config.GetVersion()).Error)
	requireNodeTestSuccess(t, db.Model(&model.Setting{}).Where("key=?", "config").UpdateColumn("value", "{}").Error)
	requireNodeTestSuccess(t, db.Create(&model.DnsServer{Type: "local", Tag: "original", Options: json.RawMessage(`{}`)}).Error)
	check := func(key []byte, tag string, rules int64) {
		t.Helper()
		got, err := os.ReadFile(keyPath)
		requireNodeTestSuccess(t, err)
		if !bytes.Equal(key, got) {
			t.Fatal("unexpected provisioning key")
		}
		requireNodeTestSuccess(t, validateNodeBackupKey(path, got))
		var servers []model.DnsServer
		requireNodeTestSuccess(t, db.Find(&servers).Error)
		var count int64
		requireNodeTestSuccess(t, db.Model(&model.RouteRule{}).Count(&count).Error)
		if len(servers) != 1 || servers[0].Tag != tag || count != rules {
			t.Fatal("wrong routing data")
		}
	}
	_, err = importDB(backupMemoryFile{bytes.NewReader(archive)})
	requireNodeTestSuccess(t, err)
	check(sourceKey, "imported", 2)
	if !RevertImport() {
		t.Fatal("database and key were not restored")
	}
	check(liveKey, "original", 0)
}
