package database

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/database/suicompat"
	"gorm.io/gorm"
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
	report := &CompatibilityReport{Version: suicompat.Version, Omitted: []CompatibilityIssue{}, Warnings: []CompatibilityIssue{}, Errors: []CompatibilityIssue{}}
	body, err := buildBackup(func(source, target *gorm.DB) (bool, error) {
		if err := projectCompatibleBackup(source, target, exclude, report); err != nil {
			return false, err
		}
		return !reportOnly && len(report.Errors) == 0 && confirmation == report.Confirmation, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return body, report, nil
}

func projectCompatibleBackup(source, target *gorm.DB, exclude string, report *CompatibilityReport) error {
	if err := target.AutoMigrate(suicompat.Models()...); err != nil {
		return err
	}
	// Keep the affected IDs from the very same snapshot as the exported rows.
	var assigned []uint
	err := source.Transaction(func(snapshot *gorm.DB) error {
		if err := snapshot.Model(&model.ClientNode{}).Joins("JOIN clients ON clients.id = client_nodes.client_id").
			Where("client_nodes.active = ?", true).Distinct().Pluck("client_nodes.client_id", &assigned).Error; err != nil {
			return err
		}
		return target.Transaction(func(projected *gorm.DB) error {
			if err := copyCompatibleTables(snapshot, projected, exclude, report); err != nil {
				return err
			}
			return copyBackupSequences(snapshot, projected)
		})
	})
	if err != nil {
		return err
	}
	nodeOnly := make(map[uint]bool, len(assigned))
	for _, id := range assigned {
		nodeOnly[id] = true
	}
	if err = inspectCompatibleDatabase(target, report, nodeOnly); err != nil {
		return err
	}
	for _, issues := range [][]CompatibilityIssue{report.Omitted, report.Warnings, report.Errors} {
		sort.Slice(issues, func(i, j int) bool {
			left, _ := json.Marshal(issues[i])
			right, _ := json.Marshal(issues[j])
			return string(left) < string(right)
		})
	}
	return confirmCompatibilityReport(report, slices.Sorted(maps.Keys(nodeOnly)))
}

// Limit the displayed list, but include every affected client in the review.
// A reassignment can change who loses all enabled local inbounds without
// changing the number of rows in any extension table.
func confirmCompatibilityReport(report *CompatibilityReport, affected []uint) error {
	const limit = 100
	issue := CompatibilityIssue{Code: "extension", Table: "clients", Field: "node_access_without_enabled_local_inbound"}
	shown := min(limit, len(affected))
	for _, id := range affected[:shown] {
		issue.ID = uint64(id)
		report.Omitted = append(report.Omitted, issue)
	}
	if len(affected) > shown {
		issue.ID = 0
		issue.Count = int64(len(affected) - shown)
		report.Omitted = append(report.Omitted, issue)
	}
	encoded, err := json.Marshal(struct {
		*CompatibilityReport
		AdditionalIDs []uint `json:"additional_ids,omitempty"`
	}{report, affected[shown:]})
	if err != nil {
		return err
	}
	digest := sha256.Sum256(encoded)
	report.Confirmation = hex.EncodeToString(digest[:])
	return nil
}

func reportCompatibleExtensions(source *gorm.DB, report *CompatibilityReport) error {
	counts := map[string]int64{}
	tables := append(append(nodeSchema(), ipControlSchema()...), warpSchema()...)
	for _, t := range append(tables, subscriptionSchema()...) {
		var count int64
		if err := source.Table(t.name).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			group := "nodes"
			if strings.HasPrefix(t.name, "ip_control_") {
				group = "ip_control"
			} else if strings.HasPrefix(t.name, "warp_") {
				group = "warp"
			} else if t.name == "subscription_fetches" || t.name == "personal_wg_profiles" {
				group = t.name
			}
			counts[group] += count
		}
	}
	for _, group := range []string{"nodes", "ip_control", "warp", "subscription_fetches", "personal_wg_profiles"} {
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
		copyRows[suicompat.Tls], copyRows[suicompat.Inbound], copyRows[suicompat.Outbound],
		copyRows[suicompat.RouteRule], copyRows[suicompat.DnsServer], copyRows[suicompat.DnsRule], copyRows[suicompat.Service], copyRows[suicompat.Endpoint], copyRows[suicompat.User], copyRows[suicompat.Tokens],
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
	if err := copyRows[suicompat.Stats](source.Where("resource IN ?", resources), target); err != nil {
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
