package database

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database/model"
)

func TestPersonalWGMigrationBackupAndRollback(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	path := config.GetDBPath()
	requireNodeTestSuccess(t, InitDB(path))
	t.Cleanup(func() { pool, _ := db.DB(); pool.Close() })
	t.Cleanup(ImportSettled)
	requireNodeTestSuccess(t, db.Create(&model.Setting{Key: "version", Value: config.GetVersion()}).Error)
	c := model.Client{Name: "wg-demo", Config: json.RawMessage("{}"), Links: json.RawMessage("[]"), Inbounds: json.RawMessage("[]")}
	requireNodeTestSuccess(t, db.Create(&c).Error)
	requireNodeTestSuccess(t, db.Migrator().DropTable(&model.PersonalWGProfile{}))
	requireNodeTestSuccess(t, initSchema(db))
	requireNodeTestSuccess(t, initSchema(db))
	keyPath := filepath.Join(filepath.Dir(path), backupKeyName)
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatal("empty migration created key")
	}
	row := model.PersonalWGProfile{ID: 1, ClientID: c.Id, ClientCreated: c.CreatedAt, Name: "test", Revision: "v1"}
	put := func(content string) {
		t.Helper()
		aead, err := PersonalWGCipher(db)
		requireNodeTestSuccess(t, err)
		requireNodeTestSuccess(t, SealPersonalWG(aead, &row, content))
		requireNodeTestSuccess(t, db.Save(&row).Error)
	}
	put("synthetic-wireguard-content")
	archive, err := GetFullBackup("")
	requireNodeTestSuccess(t, err)
	body, key, err := readFullBackup(bytes.NewReader(archive), int64(len(archive)))
	requireNodeTestSuccess(t, err)
	if len(key) != 32 || bytes.Contains(body, []byte("synthetic-wireguard-content")) {
		t.Fatal("invalid encrypted backup")
	}
	if validateBackupBytes(body, nil) == nil || validateBackupBytes(body, bytes.Repeat([]byte{7}, 32)) == nil {
		t.Fatal("missing or incorrect state key accepted")
	}
	skip, err := GetDb("clients")
	requireNodeTestSuccess(t, err)
	var count int64
	requireNodeTestSuccess(t, openBackup(t, skip).Model(&model.PersonalWGProfile{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("credentials included when clients excluded")
	}
	_, report, err := GetCompatibleBackup("", "", true)
	requireNodeTestSuccess(t, err)
	if !slices.Contains(report.Omitted, CompatibilityIssue{Code: "extension", Table: row.TableName(), Count: 1}) {
		t.Fatal("compatibility export did not report dropped profile")
	}
	row.Revision = "v2"
	put("different-content")
	check := func(expected string) {
		t.Helper()
		var got model.PersonalWGProfile
		requireNodeTestSuccess(t, db.First(&got, row.ID).Error)
		aead, err := StateCipher(false)
		requireNodeTestSuccess(t, err)
		plain, err := OpenPersonalWG(aead, &got)
		if err != nil || string(plain) != expected {
			t.Fatal("could not restore profile", err)
		}
		got.ClientCreated++
		if _, err = OpenPersonalWG(aead, &got); err == nil {
			t.Fatal("profile valid for a different client generation")
		}
	}
	_, err = importDB(backupMemoryFile{bytes.NewReader(archive)})
	requireNodeTestSuccess(t, err)
	check("synthetic-wireguard-content")
	if !RevertImport() {
		t.Fatal("database rollback failed")
	}
	check("different-content")
}
