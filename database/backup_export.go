package database

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// Keep URI delimiters in a directory name out of SQLite options.
func backupFileURI(path string) string {
	name := url.URL{Path: filepath.ToSlash(path)}
	return "file:" + name.EscapedPath()
}

// buildBackup owns one private directory per export, including any SQLite
// journals. The projection returns false for a report without a download.
func buildBackup(project func(source, target *gorm.DB) (bool, error)) (body []byte, err error) {
	source, parent, release, err := backupReadSource()
	if err != nil {
		return nil, err
	}
	defer release()

	dir, err := os.MkdirTemp(parent, ".s-ui-backup-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if cleanupErr := os.RemoveAll(dir); cleanupErr != nil {
			body, err = nil, errors.Join(err, cleanupErr)
		}
	}()

	path := filepath.Join(dir, backupDatabaseName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}

	// Only open the file just created with owner-only permissions.
	target, err := gorm.Open(sqlite.Open(backupFileURI(path)+"?mode=rw"), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		return nil, err
	}
	pool, err := target.DB()
	if err != nil {
		return nil, err
	}
	closeTarget := sync.OnceValue(pool.Close)
	defer closeTarget()
	download, err := project(source, target)
	if closeErr := closeTarget(); closeErr != nil {
		return nil, errors.Join(err, closeErr)
	}
	if err != nil || !download {
		return nil, err
	}
	return os.ReadFile(path)
}
