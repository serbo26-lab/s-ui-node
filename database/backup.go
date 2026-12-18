package database

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/alireza0/s-ui/cmd/migration"
	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/util/common"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func GetDb(exclude string) ([]byte, error) {
	excluded := make(map[string]bool)
	for _, name := range strings.Split(exclude, ",") {
		name = strings.TrimSpace(name)
		if name != "" {
			excluded[name] = true
		}
	}

	// CreateTemp, not a hand-built timestamp: two downloads in the same period
	// used to render the same name and delete the file from under each other.
	dir, err := filepath.Abs(filepath.Dir(os.Args[0]))
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, config.GetName()+"-backup-*.db")
	if err != nil {
		return nil, err
	}
	dbPath := tmp.Name()
	// SQLite opens the path itself; this handle only reserves the name.
	tmp.Close()
	defer os.Remove(dbPath)

	backupDb, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		return nil, err
	}
	backupClosed := false
	closeBackup := func() {
		if backupClosed {
			return
		}
		backupClosed = true
		if sqlDB, e := backupDb.DB(); e == nil {
			_ = sqlDB.Close()
		}
	}
	defer closeBackup()

	// Same list InitDB migrates, so no table can be live but unbacked-up.
	if err = backupDb.AutoMigrate(schemaModels()...); err != nil {
		return nil, err
	}

	source, closeSource, err := backupReadSource()
	if err != nil {
		return nil, err
	}
	defer closeSource()
	err = source.Transaction(func(snapshot *gorm.DB) error {
		for _, t := range schema() {
			if excluded[t.name] {
				continue
			}
			if err := t.copyRows(snapshot, backupDb); err != nil {
				return common.NewErrorf("backing up %s: %v", t.name, err)
			}
		}
		return copyBackupSequences(snapshot, backupDb)
	})
	if err != nil {
		return nil, err
	}

	// Fold the WAL in, or the bytes read below miss whatever is still in it.
	if err = backupDb.Exec("PRAGMA wal_checkpoint(TRUNCATE);").Error; err != nil {
		return nil, err
	}
	closeBackup()

	return os.ReadFile(dbPath)
}

func ImportDB(file multipart.File) ([]string, error) {
	backupImportMu.Lock()
	defer backupImportMu.Unlock()
	cleared, err := importDB(file)
	if err != nil {
		return nil, err
	}
	return cleared, SendSighup()
}

func importDB(file multipart.File) ([]string, error) {
	var signature [4]byte
	if _, err := io.ReadFull(file, signature[:]); err != nil {
		return nil, common.NewError("Invalid db file format")
	}
	if _, err := file.Seek(0, 0); err != nil {
		return nil, err
	}
	if bytes.Equal(signature[:], []byte{'P', 'K', 3, 4}) {
		size, err := file.Seek(0, io.SeekEnd)
		if err != nil {
			return nil, err
		}
		body, key, err := readFullBackup(file, size)
		if err != nil {
			return nil, err
		}
		return importSQLite(backupMemoryFile{bytes.NewReader(body)}, key, len(key) > 0)
	}
	return importSQLite(file, nil, false)
}

func importSQLite(file multipart.File, suppliedKey []byte, replaceKey bool) ([]string, error) {
	files, err := openRestoreFiles(config.GetDBPath())
	if err != nil {
		return nil, err
	}
	defer files.root.Close()
	if err := files.stageDatabase(file); err != nil {
		return nil, err
	}
	defer files.discardStagedDatabase()
	cleared, err := prepareImport(files.path(files.database + ".temp"))
	if err != nil {
		return nil, err
	}
	return cleared, files.installDatabase(suppliedKey, replaceKey)
}

// A crash can leave a journal alongside the temporary file. Applying it to
// the next upload would alter the candidate before its version is read.
func (files restoreFiles) discardStagedDatabase() error {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := files.root.Remove(files.database + ".temp" + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (files restoreFiles) stageDatabase(file multipart.File) (err error) {
	valid, err := IsSQLiteDB(file)
	if err != nil {
		return err
	}
	if !valid {
		return common.NewError("Invalid db file format")
	}
	if _, err = file.Seek(0, 0); err != nil {
		return err
	}
	tempName := files.database + ".temp"
	if err = files.discardStagedDatabase(); err != nil {
		return err
	}
	tempFile, err := files.root.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = files.discardStagedDatabase()
		}
	}()
	copied, copyErr := io.Copy(tempFile, io.LimitReader(file, backupLimit+1))
	closeErr := tempFile.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if copied > backupLimit {
		return common.NewError("Backup file too large")
	}
	return validateImport(files.path(tempName))
}

func (files restoreFiles) installDatabase(suppliedKey []byte, replaceKey bool) error {
	journal := backupPairJournal{Version: 1, Fallback: fmt.Sprintf("%s.backup-%d", files.database, time.Now().UnixNano())}
	if err := files.prepareRecovery(&journal, suppliedKey, replaceKey); err != nil {
		return err
	}
	if err := files.moveCurrentDatabase(journal, replaceKey); err != nil {
		return err
	}
	if err := files.activateImport(journal, suppliedKey, replaceKey); err != nil {
		files.rollbackImport(journal, replaceKey)
		return err
	}
	logger.Info("database imported; previous database kept at ", files.path(journal.Fallback))
	return nil
}

func (files restoreFiles) prepareRecovery(journal *backupPairJournal, suppliedKey []byte, replaceKey bool) error {
	tempName := files.database + ".temp"
	oldKey, keyErr := files.root.ReadFile(backupKeyName)
	if keyErr != nil && !os.IsNotExist(keyErr) {
		return keyErr
	}
	selectedKey := oldKey
	if replaceKey {
		selectedKey = suppliedKey
	}
	if err := validateNodeBackupKey(files.path(tempName), selectedKey); err != nil {
		return err
	}
	if err := checkpointForRestore(); err != nil {
		return err
	}
	if !replaceKey {
		return nil
	}
	journal.OldKey = keyErr == nil
	if journal.OldKey {
		if err := files.writePrivate(journal.Fallback+".key", oldKey); err != nil {
			return err
		}
	}
	if err := files.writeJournal(*journal); err != nil {
		files.cancelRecovery(*journal)
		return err
	}
	return nil
}

// Only before the live database is moved. Once a database has been saved,
// its companion key must remain available for recovery.
func (files restoreFiles) cancelRecovery(journal backupPairJournal) {
	if err := files.root.Remove(files.journalName()); err != nil && !os.IsNotExist(err) {
		logger.Warning("unable to remove unused restore journal")
		return
	}
	if journal.OldKey {
		if err := files.root.Remove(journal.Fallback + ".key"); err != nil && !os.IsNotExist(err) {
			logger.Warning("unable to remove unused restore key")
		}
	}
}

// A successful PRAGMA call can return a busy checkpoint. A separate reader
// can still hold the old pages and the WAL can contain committed writes.
// Leave both databases in place until the previous file can stand alone.
func checkpointForRestore() error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	var busy, frames, copied int
	if err := sqlDB.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &copied); err != nil {
		return fmt.Errorf("restore checkpoint failed: %w", err)
	}
	if busy != 0 || frames != copied {
		return common.NewError("restore checkpoint busy, retry after other database operations finish")
	}
	return nil
}

func (files restoreFiles) moveCurrentDatabase(journal backupPairJournal, replaceKey bool) error {
	if err := files.closeAndMove(journal.Fallback); err != nil {
		if replaceKey {
			files.cancelRecovery(journal)
		}
		reopen(files.path(files.database))
		return err
	}
	return nil
}

func (files restoreFiles) closeAndMove(fallback string) error {
	pool, err := db.DB()
	if err != nil {
		return err
	}
	if err := pool.Close(); err != nil {
		return err
	}
	// A writer may have committed between the checkpoint and closing the
	// pool. Never discard such a WAL when another connection kept it alive.
	info, err := files.root.Lstat(files.database + "-wal")
	if err == nil && (info.Size() != 0 || !info.Mode().IsRegular()) {
		return common.NewError("database changed after restore checkpoint")
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	files.removeSidecars(files.database)
	return files.root.Rename(files.database, fallback)
}

func (files restoreFiles) rollbackImport(journal backupPairJournal, replaceKey bool) {
	if !replaceKey {
		files.restoreFallback(journal.Fallback)
		return
	}
	journal.Ready = false
	if files.writeJournal(journal) != nil {
		logger.Error("restore pair journal failed")
		return
	}
	if files.recoverPair() != nil {
		logger.Error("restore pair rollback failed")
		return
	}
	reopen(files.path(files.database))
}

func (files restoreFiles) activateImport(journal backupPairJournal, suppliedKey []byte, replaceKey bool) error {
	if replaceKey {
		if err := files.writePrivate(backupKeyName, suppliedKey); err != nil {
			return err
		}
	}
	if err := files.root.Rename(files.database+".temp", files.database); err != nil {
		return err
	}
	if replaceKey {
		journal.Ready = true
		if err := files.writeJournal(journal); err != nil {
			return err
		}
	}
	if err := OpenDB(files.path(files.database)); err != nil {
		return common.NewErrorf("Error opening imported db: %v", err)
	}
	return nil
}

// validateImport rejects a SQLite file that is not an s-ui database, before it
// can replace the live one.
func validateImport(path string) error {
	candidate, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		return common.NewErrorf("Error checking db: %v", err)
	}
	defer func() {
		if sqlDB, e := candidate.DB(); e == nil {
			_ = sqlDB.Close()
		}
	}()

	// settings carries the schema version and session secret; without clients
	// and inbounds it is not a panel backup whatever else it holds.
	for _, required := range []string{"settings", "clients", "inbounds"} {
		if !candidate.Migrator().HasTable(required) {
			return common.NewErrorf("Not an s-ui database: table %q is missing", required)
		}
	}

	// The file parses and carries the expected tables, but its pages may still
	// be corrupt: quick_check is the cheap integrity scan (a full
	// integrity_check re-validates every index entry, which an upload is not
	// worth while the panel waits on the answer).
	var integrityResult string
	if err := candidate.Raw("PRAGMA quick_check").Scan(&integrityResult).Error; err != nil {
		return common.NewErrorf("Error checking db integrity: %v", err)
	}
	if integrityResult != "ok" {
		return common.NewErrorf("Database integrity check failed: %s", integrityResult)
	}
	return nil
}

// tlsPairs are the certificate/key settings the web and sub servers load when
// they start.
var tlsPairs = [][2]string{
	{"webCertFile", "webKeyFile"},
	{"subCertFile", "subKeyFile"},
}

// prepareImport runs all versioned migrations on the staged file. Use a
// rollback journal so committed changes move with the file on rename.
func prepareImport(path string) ([]string, error) {
	candidate, err := gorm.Open(sqlite.Open(path+"?_journal_mode=DELETE"), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		return nil, common.NewErrorf("Error opening staged db: %v", err)
	}
	pool, err := candidate.DB()
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	if err := migration.Migrate(candidate); err != nil {
		return nil, common.NewErrorf("Error migrating db: %v", err)
	}
	if err := initSchema(candidate); err != nil {
		return nil, common.NewErrorf("Error initialising imported db: %v", err)
	}
	if err := prepareNodeRestore(candidate); err != nil {
		return nil, common.NewErrorf("Error preparing restored nodes: %v", err)
	}
	return clearUnusableTLS(candidate)
}

// clearUnusableTLS empties every certificate/key pair in the database
// that this server cannot load, and returns the keys it emptied. A backup
// carries the paths of the server it was taken on; restored elsewhere, they
// stopped the panel at the restart that follows the import, with nothing left
// to reach it through and fix them (#1374). A half-set pair is cleared too: the
// servers refuse to start on one of those just the same.
func clearUnusableTLS(candidate *gorm.DB) ([]string, error) {
	var cleared []string
	for _, pair := range tlsPairs {
		var values [2]string
		for i, key := range pair {
			var row model.Setting
			if err := candidate.Where("key = ?", key).Limit(1).Find(&row).Error; err != nil {
				return nil, common.NewErrorf("Error reading %s: %v", key, err)
			}
			values[i] = row.Value
		}
		if values[0] == "" && values[1] == "" {
			continue
		}
		if values[0] != "" && values[1] != "" {
			_, loadErr := tls.LoadX509KeyPair(values[0], values[1])
			if loadErr == nil {
				continue
			}
			logger.Warning("import: clearing ", pair[0], " and ", pair[1], ": ", loadErr)
		} else {
			logger.Warning("import: clearing ", pair[0], " and ", pair[1], ": only one of the pair is set")
		}
		if err := candidate.Model(&model.Setting{}).Where("key IN ?", pair[:]).Update("value", "").Error; err != nil {
			return nil, common.NewErrorf("Error clearing %s and %s: %v", pair[0], pair[1], err)
		}
		cleared = append(cleared, pair[0], pair[1])
	}
	return cleared, nil
}

// removeSidecars drops the -wal and -shm files belonging to name; they describe
// the database being replaced, not the one taking its place.
func (files restoreFiles) removeSidecars(name string) {
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := files.root.Remove(name + suffix); err != nil && !os.IsNotExist(err) {
			logger.Warning("unable to remove ", files.path(name+suffix), ": ", err)
		}
	}
}

// reopen restores the connection pool after an import gave up.
func reopen(path string) {
	if err := InitDB(path); err != nil {
		logger.Error("unable to reopen the database after a failed import: ", err)
	}
}

func (files restoreFiles) restoreFallback(fallback string) {
	files.removeSidecars(files.database)
	if err := files.root.Rename(fallback, files.database); err != nil {
		logger.Error("unable to restore the database after a failed import: ", err)
		return
	}
	reopen(files.path(files.database))
}

func IsSQLiteDB(file io.Reader) (bool, error) {
	signature := []byte("SQLite format 3\x00")
	buf := make([]byte, len(signature))
	// ReadFull: a single Read may return short and compare a partial buffer.
	if _, err := io.ReadFull(file, buf); err != nil {
		return false, err
	}
	return bytes.Equal(buf, signature), nil
}

func SendSighup() error {
	// Get the current process
	process, err := os.FindProcess(os.Getpid())
	if err != nil {
		return err
	}

	// Send SIGHUP to the current process
	go func() {
		time.Sleep(3 * time.Second)
		if runtime.GOOS == "windows" {
			err = process.Kill()
		} else {
			err = process.Signal(syscall.SIGHUP)
		}
		if err != nil {
			logger.Error("send signal SIGHUP failed:", err)
		}
	}()
	return nil
}
