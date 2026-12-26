package database

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestBackupUsesOpenDatabaseDirectory(t *testing.T) {
	// The configured folder may differ from the open database. A URI
	// delimiter in the real path must remain part of the filename.
	parent := filepath.Join(t.TempDir(), "data #1 50%")
	requireNodeTestSuccess(t, InitDB(filepath.Join(parent, "custom.db")))
	pool, err := db.DB()
	requireNodeTestSuccess(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	assertPrivateBackupWorkspace(t, parent)
	body, err := GetDb("")
	requireNodeTestSuccess(t, err)
	if !openBackup(t, body).Migrator().HasTable("users") {
		t.Fatal("native export lost the users table")
	}
	compatibleDownload(t, "")
	t.Setenv("SUI_DB_FOLDER", parent)
	archive, err := GetFullBackup("")
	requireNodeTestSuccess(t, err)
	openNodeArchive(t, archive)
}

func TestInMemoryBackupUsesPrivateTemporaryDirectory(t *testing.T) {
	parent := t.TempDir()
	t.Setenv("TMPDIR", parent)
	t.Setenv("TEMP", parent)
	t.Setenv("TMP", parent)
	live, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	requireNodeTestSuccess(t, err)
	pool, err := live.DB()
	requireNodeTestSuccess(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	requireNodeTestSuccess(t, initSchema(live))
	previous := db
	db = live
	t.Cleanup(func() { db = previous })

	assertPrivateBackupWorkspace(t, parent)
	body, err := GetDb("")
	requireNodeTestSuccess(t, err)
	if len(body) == 0 {
		t.Fatal("empty in-memory export")
	}
	compatibleDownload(t, "")
	requireNodeTestSuccess(t, pool.Ping())
}

func assertPrivateBackupWorkspace(t *testing.T, parent string) {
	t.Helper()
	expected, err := os.Stat(parent)
	requireNodeTestSuccess(t, err)
	other := filepath.Join(parent, ".s-ui-backup-unrelated")
	requireNodeTestSuccess(t, os.Mkdir(other, 0o700))
	saved := filepath.Join(other, "panel.db-wal")
	requireNodeTestSuccess(t, os.WriteFile(saved, []byte("keep"), 0o600))

	rejected := errors.New("stop projection")
	var dir string
	body, err := buildBackup(func(_, target *gorm.DB) (bool, error) {
		var path string
		requireNodeTestSuccess(t, target.Raw("SELECT file FROM pragma_database_list WHERE name='main'").Row().Scan(&path))
		dir = filepath.Dir(path)
		root, err := os.Stat(filepath.Dir(dir))
		requireNodeTestSuccess(t, err)
		if !os.SameFile(root, expected) {
			t.Fatal("unexpected parent of backup workspace")
		}
		checkBackupMode(t, dir, os.ModeDir|0o700)
		checkBackupMode(t, path, 0o600)

		// Simulate sidecars left after a failed projection. They belong
		// to this export, unlike any WAL in a sibling workspace.
		pool, err := target.DB()
		requireNodeTestSuccess(t, err)
		requireNodeTestSuccess(t, pool.Close())
		for _, suffix := range []string{"-journal", "-wal", "-shm"} {
			requireNodeTestSuccess(t, os.WriteFile(path+suffix, []byte("temporary"), 0o600))
		}
		return false, rejected
	})
	if !errors.Is(err, rejected) || body != nil {
		t.Fatal("failed projection returned unexpected result", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("backup workspace or sidecars leaked", err)
	}
	kept, err := os.ReadFile(saved)
	requireNodeTestSuccess(t, err)
	if string(kept) != "keep" {
		t.Fatal("unrelated sidecar changed")
	}
}

func checkBackupMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	requireNodeTestSuccess(t, err)
	mode := info.Mode()
	if runtime.GOOS == "windows" {
		// Windows reports the same read/write bits for all three classes.
		// NTFS access lists are not represented in os.FileMode.
		mode &^= 0o077
	}
	if mode != want {
		t.Fatalf("backup mode %v, want %v", info.Mode(), want)
	}
}
