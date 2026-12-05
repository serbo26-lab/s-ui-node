package database

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/alireza0/s-ui/database/suicompat"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// CompatibilityIssue names a location, never its credentials or JSON values.
type CompatibilityIssue struct {
	Code  string `json:"code"`
	Table string `json:"table,omitempty"`
	ID    uint64 `json:"id,omitempty"`
	Field string `json:"field,omitempty"`
	Count int64  `json:"count,omitempty"`
}

type CompatibilityReport struct {
	Version      string               `json:"version"`
	Omitted      []CompatibilityIssue `json:"omitted"`
	Warnings     []CompatibilityIssue `json:"warnings"`
	Errors       []CompatibilityIssue `json:"errors"`
	Confirmation string               `json:"confirmation"`
}

// GetCompatibleBackup projects one read transaction onto the frozen upstream
// schema. A download must confirm the same omissions the operator reviewed.
func GetCompatibleBackup(exclude, confirmation string, reportOnly bool) ([]byte, *CompatibilityReport, error) {
	for _, name := range strings.Split(exclude, ",") {
		if name != "" && name != "stats" && name != "changes" {
			return nil, nil, fmt.Errorf("unsupported backup exclusion")
		}
	}
	file, err := os.CreateTemp(filepath.Dir(os.Args[0]), "s-ui-compatible-*.db")
	if err != nil {
		return nil, nil, err
	}
	path := file.Name()
	if err = file.Close(); err != nil {
		os.Remove(path)
		return nil, nil, err
	}
	defer os.Remove(path)
	target, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		return nil, nil, err
	}
	pool, err := target.DB()
	if err != nil {
		return nil, nil, err
	}
	defer pool.Close()
	if err = target.AutoMigrate(suicompat.Models()...); err != nil {
		return nil, nil, err
	}
	report := &CompatibilityReport{Version: suicompat.Version, Omitted: []CompatibilityIssue{}, Warnings: []CompatibilityIssue{}, Errors: []CompatibilityIssue{}}
	source, closeSource, err := backupReadSource()
	if err != nil {
		return nil, nil, err
	}
	defer closeSource()
	err = source.Transaction(func(snapshot *gorm.DB) error {
		return target.Transaction(func(projected *gorm.DB) error {
			if err := copyCompatibleTables(snapshot, projected, exclude, report); err != nil {
				return err
			}
			return copyBackupSequences(snapshot, projected)
		})
	})
	if err != nil {
		return nil, nil, err
	}
	if err = inspectCompatibleDatabase(target, report); err != nil {
		return nil, nil, err
	}
	for _, issues := range [][]CompatibilityIssue{report.Omitted, report.Warnings, report.Errors} {
		sort.Slice(issues, func(i, j int) bool {
			left, _ := json.Marshal(issues[i])
			right, _ := json.Marshal(issues[j])
			return string(left) < string(right)
		})
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		return nil, nil, err
	}
	digest := sha256.Sum256(encoded)
	report.Confirmation = hex.EncodeToString(digest[:])
	if reportOnly || len(report.Errors) > 0 || confirmation != report.Confirmation {
		return nil, report, nil
	}
	if err = pool.Close(); err != nil {
		return nil, nil, err
	}
	body, err := os.ReadFile(path)
	return body, report, err
}

func reportCompatibleExtensions(source *gorm.DB, report *CompatibilityReport) error {
	counts := map[string]int64{}
	for _, t := range append(nodeSchema(), ipControlSchema()...) {
		var count int64
		if err := source.Table(t.name).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			group := "nodes"
			if strings.HasPrefix(t.name, "ip_control_") {
				group = "ip_control"
			}
			counts[group] += count
		}
	}
	for _, group := range []string{"nodes", "ip_control"} {
		if counts[group] > 0 {
			report.Omitted = append(report.Omitted, CompatibilityIssue{Code: "extension", Table: group, Count: counts[group]})
		}
	}
	return nil
}

func copyCompatibleTables(source, target *gorm.DB, exclude string, report *CompatibilityReport) error {
	if err := reportCompatibleExtensions(source, report); err != nil {
		return err
	}
	if err := copyCompatibleSettings(source, target, report); err != nil {
		return err
	}
	if err := copyCompatibleClients(source, target, report); err != nil {
		return err
	}
	for _, copyTable := range []func(*gorm.DB, *gorm.DB) error{
		copyCompatibleRows[suicompat.Tls], copyCompatibleRows[suicompat.Inbound], copyCompatibleRows[suicompat.Outbound],
		copyCompatibleRows[suicompat.Service], copyCompatibleRows[suicompat.Endpoint], copyCompatibleRows[suicompat.User], copyCompatibleRows[suicompat.Tokens],
	} {
		if err := copyTable(source, target); err != nil {
			return err
		}
	}
	excluded := "," + exclude + ","
	if !strings.Contains(excluded, ",stats,") {
		if err := copyCompatibleStats(source, target, report); err != nil {
			return err
		}
	}
	if !strings.Contains(excluded, ",changes,") {
		return copyCompatibleChanges(source, target, report)
	}
	return nil
}

func copyCompatibleStats(source, target *gorm.DB, report *CompatibilityReport) error {
	resources := []string{"inbound", "outbound", "user"}
	if err := copyCompatibleRows[suicompat.Stats](source.Where("resource IN ?", resources), target); err != nil {
		return err
	}
	var count int64
	if err := source.Table("stats").Where("resource NOT IN ?", resources).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		report.Omitted = append(report.Omitted, CompatibilityIssue{Code: "extension", Table: "stats", Count: count})
	}
	return nil
}

func copyCompatibleRows[T any](source, target *gorm.DB) error {
	columns, err := target.Migrator().ColumnTypes(new(T))
	if err != nil {
		return err
	}
	names := make([]string, 0, len(columns))
	for _, column := range columns {
		names = append(names, column.Name())
	}
	var rows []map[string]any
	if err := source.Model(new(T)).Select(names).Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	// Map inserts retain explicit false/zero/NULL values; struct inserts can
	// substitute GORM defaults, notably enable=true on a disabled inbound.
	statement := &gorm.Statement{DB: target}
	if err := statement.Parse(new(T)); err != nil {
		return err
	}
	for start := 0; start < len(rows); start += 100 {
		end := min(start+100, len(rows))
		if err := target.Table(statement.Schema.Table).Create(rows[start:end]).Error; err != nil {
			return err
		}
	}
	return nil
}

func copyCompatibleSettings(source, target *gorm.DB, report *CompatibilityReport) error {
	var rows []suicompat.Setting
	if err := source.Order("id").Find(&rows).Error; err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, row := range rows {
		if !suicompat.SettingSupported(row.Key) {
			report.Omitted = append(report.Omitted, CompatibilityIssue{Code: "extension", Table: "settings", ID: uint64(row.Id)})
			continue
		}
		if seen[row.Key] {
			report.Errors = append(report.Errors, CompatibilityIssue{Code: "duplicate_setting", Table: "settings", ID: uint64(row.Id)})
			continue
		}
		seen[row.Key] = true
		if row.Key == "version" {
			row.Value = suicompat.Version
		}
		if err := target.Create(&row).Error; err != nil {
			return err
		}
	}
	if !seen["version"] {
		return target.Create(&suicompat.Setting{Key: "version", Value: suicompat.Version}).Error
	}
	return nil
}

func copyCompatibleClients(source, target *gorm.DB, report *CompatibilityReport) error {
	var rows []suicompat.Client
	if err := source.Order("id").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		var credentials map[string]json.RawMessage
		if len(row.Config) > 0 && json.Unmarshal(row.Config, &credentials) != nil {
			report.Errors = append(report.Errors, CompatibilityIssue{Code: "invalid_json", Table: "clients", ID: uint64(row.Id), Field: "config"})
		}
		for protocol := range credentials {
			if !suicompat.ClientProtocolSupported(protocol) {
				delete(credentials, protocol)
				report.Omitted = append(report.Omitted, CompatibilityIssue{Code: "client_protocol", Table: "clients", ID: uint64(row.Id)})
			}
		}
		if len(row.Config) > 0 {
			body, err := json.Marshal(credentials)
			if err != nil {
				return err
			}
			row.Config = body
		}
		if err := target.Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func copyCompatibleChanges(source, target *gorm.DB, report *CompatibilityReport) error {
	var rows []suicompat.Changes
	if err := source.Order("id").Find(&rows).Error; err != nil {
		return err
	}
	var omitted int64
	for _, row := range rows {
		body, ok := suicompat.Change(row.Key, row.Obj)
		if !ok {
			omitted++
			continue
		}
		row.Obj = body
		if err := target.Create(&row).Error; err != nil {
			return err
		}
	}
	if omitted > 0 {
		report.Omitted = append(report.Omitted, CompatibilityIssue{Code: "extension", Table: "changes", Count: omitted})
	}
	return nil
}
