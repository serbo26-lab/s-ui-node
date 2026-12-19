package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database"
)

func backupDb(output, exclude string) error {
	if output == "" {
		return errors.New("-output is required (use - for stdout)")
	}
	if exclude != "" {
		for _, part := range strings.Split(exclude, ",") {
			switch strings.TrimSpace(part) {
			case "changes", "stats":
			default:
				return fmt.Errorf("invalid exclusion %q (expected changes or stats)", part)
			}
		}
	}
	src := config.GetDBPath()
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("expected a nonempty source database")
	}
	if output != "-" {
		if err := checkBackupDestination(src, info, output); err != nil {
			return err
		}
	}
	// This is a standalone CLI process. GORM debug traces go to stdout
	// and must never be interleaved with a binary download.
	if err := os.Unsetenv("SUI_DEBUG"); err != nil {
		return err
	}
	if err := database.ValidateBackupSource(src); err != nil {
		return err
	}
	if err := database.InitDB(src); err != nil {
		return err
	}
	data, err := database.GetDb(exclude)
	if err != nil {
		return err
	}
	if output == "-" {
		_, err = os.Stdout.Write(data)
		return err
	}
	if err := saveBackup(output, data); err != nil {
		return err
	}
	fmt.Println("backup saved to", output)
	return nil
}

func checkBackupDestination(src string, info os.FileInfo, output string) error {
	target, err := os.Lstat(output)
	if err == nil && (!target.Mode().IsRegular() || os.SameFile(info, target)) {
		return errors.New("expected a separate regular output file")
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	dir, err := os.Stat(filepath.Dir(output))
	if err != nil {
		return err
	}
	parent, err := os.Stat(filepath.Dir(src))
	if err != nil {
		return err
	}
	if os.SameFile(parent, dir) {
		for _, suffix := range []string{"-shm", "-wal", "-journal"} {
			if filepath.Base(output) == filepath.Base(src)+suffix {
				return errors.New("cannot overwrite a SQLite sidecar")
			}
		}
	}
	return nil
}

// Publish only a complete file. A short write, failed sync or failed close
// leaves an earlier backup in place.
func saveBackup(output string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(output), ".s-ui-save-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), output)
}
