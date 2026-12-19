package cmd

import (
	"bytes"
	"database/sql"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database"
)

func TestBackupProcess(t *testing.T) {
	if os.Getenv("SUI_TEST_BACKUP") != "1" {
		return
	}
	flag.CommandLine = flag.NewFlagSet("sui", flag.ExitOnError)
	os.Args = append([]string{"sui", "backup"}, os.Args[3:]...)
	ParseCmd()
	os.Exit(0)
}

func backupCommand(args ...string) *exec.Cmd {
	c := exec.Command(os.Args[0], append([]string{"-test.run=^TestBackupProcess$", "--"}, args...)...)
	c.Env = append(os.Environ(), "SUI_TEST_BACKUP=1", "SUI_DEBUG=true")
	return c
}

func TestBackupCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SUI_DB_FOLDER", dir)
	src := config.GetDBPath()
	dest := filepath.Join(dir, "save.db")
	fail := func(args ...string) {
		t.Helper()
		var diag bytes.Buffer
		c := backupCommand(args...)
		c.Stderr = &diag
		if out, err := c.Output(); err == nil || len(out) != 0 || diag.Len() == 0 {
			t.Errorf("%v: err=%v stdout=%d stderr=%d", args, err, len(out), diag.Len())
		}
	}
	fail("-output", dest)
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Error("missing input silently initialized")
	}
	if err := database.InitDB(src); err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Exec("UPDATE users SET username = 'sample'").Error; err != nil {
		t.Fatal(err)
	}
	fail()
	fail("-invalid")
	fail("-output")
	fail("-output", dest, "extra")
	fail("-output", dest, "-exclude", "users")
	fail("-output", filepath.Join(dir, "missing", "file"))
	fail("-output", dir)
	fail("-output", src)
	fail("-output", src+"-wal")
	if t.Failed() {
		return
	}
	for _, output := range []string{dest, "-"} {
		out, err := backupCommand("-output", output, "-exclude", "changes,stats").Output()
		if err != nil {
			t.Fatal(err)
		}
		if output == "-" {
			if !bytes.HasPrefix(out, []byte("SQLite format 3\x00")) {
				t.Fatal("stdout is not SQLite")
			}
			if err := os.WriteFile(dest, out, 0600); err != nil {
				t.Fatal(err)
			}
		}
		verifyBackup(t, dest)
	}
	previous, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	if err := os.WriteFile(config.GetDBPath(), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	fail("-output", dest)
	fail("-output", "-")
	if current, err := os.ReadFile(dest); err != nil || !bytes.Equal(previous, current) {
		t.Error("previous backup lost")
	}
}

func verifyBackup(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite3", path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for query, want := range map[string]string{"PRAGMA integrity_check": "ok", "SELECT username FROM users": "sample"} {
		var got string
		if err := db.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Fatalf("%s = %q, err=%v", query, got, err)
		}
	}
}
