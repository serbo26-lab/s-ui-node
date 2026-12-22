package migration

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/config"

	"golang.org/x/mod/semver"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// MigrateDb upgrades the configured installation. The first install has no DB.
func MigrateDb() error {
	path := config.GetDBPath()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		fmt.Println("Database not found")
		return nil
	} else if err != nil {
		return err
	}

	db, err := gorm.Open(sqlite.Open(path))
	if err != nil {
		return err
	}
	defer func() {
		if sqlDB, e := db.DB(); e == nil {
			_ = sqlDB.Close()
		}
	}()

	return Migrate(db)
}

// Migrate upgrades the supplied database in one transaction. Restore passes a
// staged copy, so neither a newer schema nor a failed legacy migration can
// displace the running database.
func Migrate(db *gorm.DB) error {
	// GORM normally logs the expanded failing SQL, including configuration and secrets.
	tx := db.Session(&gorm.Session{Logger: logger.Discard}).Begin()
	if tx.Error != nil {
		return tx.Error
	}
	committed := false
	defer func() {
		if !committed {
			tx.Rollback()
		}
	}()

	currentVersion := config.GetVersion()
	dbVersion, err := sourceVersion(tx, currentVersion)
	if err != nil {
		return err
	}
	fmt.Println("Current version:", currentVersion, "\nDatabase version:", dbVersion)

	if currentVersion == dbVersion {
		fmt.Println("Database is up to date, no need to migrate")
		return nil
	}

	fmt.Println("Start migrating database...")

	if err := migrateSchema(tx, dbVersion); err != nil {
		return err
	}
	if err := setVersion(tx, currentVersion); err != nil {
		return fmt.Errorf("update version failed: %w", err)
	}

	if recorded, err := sourceVersion(tx, currentVersion); err != nil || recorded != currentVersion {
		return errors.New("database version was not recorded consistently")
	}
	if err := tx.Commit().Error; err != nil {
		return fmt.Errorf("committing migration: %w", err)
	}
	committed = true
	fmt.Println("Migration done!")
	return nil
}

func migrateSchema(tx *gorm.DB, dbVersion string) error {
	// Before 1.2
	if dbVersion == "" {
		if err := to1_1(tx); err != nil {
			return fmt.Errorf("migration to 1.1 failed: %w", err)
		}
		if err := to1_2(tx); err != nil {
			return fmt.Errorf("migration to 1.2 failed: %w", err)
		}
		dbVersion = "1.2"
	}

	// Before 1.3. Was dbVersion[0:3], which panics on a short value.
	if major, minor := majorMinor(dbVersion); major == 1 && minor == 2 {
		if err := to1_3(tx); err != nil {
			return fmt.Errorf("migration to 1.3 failed: %w", err)
		}
	}

	// Run every applicable migration in release order in the same transaction.
	steps := []struct {
		version string
		apply   func(*gorm.DB) error
	}{
		{"1.5.1", to1_5_1},
		{"1.5.2", to1_5_2},
		{"1.6.0", to1_6_0},
		{"1.6.1", to1_6_1},
		{"1.6.3", to1_6_3},
		{"1.6.4", to1_6_4},
		{"1.6.12", migrateTo1612},
		{"1.7.0", migrateTo170},
	}
	for _, step := range steps {
		if compareVersions(dbVersion, step.version) >= 0 {
			continue
		}
		if err := step.apply(tx); err != nil {
			return fmt.Errorf("migration to %s failed: %w", step.version, err)
		}
	}
	return nil
}

// Only a missing or explicitly empty version selects the pre-1.2 migrations.
// Existing installations can have duplicate settings. Conflicting versions
// must not select a migration based on SQLite row order.
func sourceVersion(tx *gorm.DB, current string) (string, error) {
	var rows []struct{ Value *string }
	if err := tx.Raw("SELECT DISTINCT value FROM settings WHERE key = ? LIMIT 2", "version").Scan(&rows).Error; err != nil {
		return "", fmt.Errorf("reading database version: %w", err)
	}
	if len(rows) == 0 {
		return "", nil
	}
	if len(rows) != 1 || rows[0].Value == nil {
		return "", errors.New("ambiguous or missing database version value")
	}
	value := *rows[0].Value
	if value == "" {
		return "", nil
	}

	// The migration gates below intentionally tolerate partial numeric input.
	// Validate the full release tag first so malformed or overflowing versions
	// cannot fall back to an older schema.
	source := "v" + strings.TrimPrefix(strings.TrimSpace(value), "v")
	target := "v" + strings.TrimPrefix(current, "v")
	if !semver.IsValid(source) || !semver.IsValid(target) {
		return "", errors.New("invalid database or panel version")
	}
	if semver.Compare(source, target) > 0 {
		return "", errors.New("database requires a newer panel version")
	}
	return strings.TrimSpace(value), nil
}

// setVersion records the schema version, inserting the row when it is absent.
// A plain UPDATE affects zero rows and reports no error, so after a settings
// reset every migrate replayed the whole legacy chain and recorded nothing.
func setVersion(tx *gorm.DB, version string) error {
	res := tx.Exec("UPDATE settings SET value = ? WHERE key = ?", version, "version")
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}
	return tx.Exec("INSERT INTO settings (key, value) VALUES (?, ?)", "version", version).Error
}

// compareVersions orders two dotted versions numerically, returning -1, 0 or 1.
// Not as strings: "1.10.0" < "1.5.1" lexicographically, so the release after
// 1.9 would replay to1_5_1 against every database. A missing component counts
// as zero, so "1.2" and "1.2.0" compare equal.
func compareVersions(a, b string) int {
	av, bv := parseVersion(a), parseVersion(b)
	for i := range av {
		switch {
		case av[i] < bv[i]:
			return -1
		case av[i] > bv[i]:
			return 1
		}
	}
	return 0
}

func majorMinor(v string) (int, int) {
	parsed := parseVersion(v)
	return parsed[0], parsed[1]
}

// parseVersion reads up to three numeric components. Anything unparseable
// stops the scan and leaves the rest zero, so garbage sorts as the oldest
// version rather than panicking.
func parseVersion(v string) [3]int {
	var parsed [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	if v == "" {
		return parsed
	}
	for i, part := range strings.SplitN(v, ".", 3) {
		n, err := strconv.Atoi(part)
		if err != nil {
			return parsed
		}
		parsed[i] = n
	}
	return parsed
}
