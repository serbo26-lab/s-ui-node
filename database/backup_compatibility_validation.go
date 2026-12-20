package database

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database/suicompat"
	"github.com/sagernet/sing-box/option"
	"gorm.io/gorm"
)

func inspectCompatibleDatabase(target *gorm.DB, report *CompatibilityReport, nodeOnly map[uint]bool) error {
	// An extended module must supply a new target validator, not silently use
	// its wider parser to promise compatibility with ordinary sing-box.
	if !compatibleCoreModule() {
		report.Errors = append(report.Errors, CompatibilityIssue{Code: "core_version"})
		return nil
	}
	ctx := core.Context(context.Background(), core.InboundRegistry(), core.OutboundRegistry(), core.EndpointRegistry(), core.DNSTransportRegistry(), core.ServiceRegistry(), core.CertificateProviderRegistry())
	var settings []suicompat.Setting
	if err := target.Find(&settings).Error; err != nil {
		return err
	}
	for _, setting := range settings {
		if setting.Key == "config" {
			checkCompatibleJSON(ctx, report, "settings", uint64(setting.Id), "config", []byte(setting.Value))
			var value any
			if json.Unmarshal([]byte(setting.Value), &value) == nil {
				inspectExternalFiles(value, "settings", uint64(setting.Id), "config", report)
			}
		}
		if setting.Value != "" && (setting.Key == "webCertFile" || setting.Key == "webKeyFile" || setting.Key == "subCertFile" || setting.Key == "subKeyFile") {
			report.Warnings = append(report.Warnings, CompatibilityIssue{Code: "external_file", Table: "settings", ID: uint64(setting.Id), Field: setting.Key})
		}
	}
	for _, entry := range []struct{ table, group string }{{"inbounds", "inbounds"}, {"outbounds", "outbounds"}, {"services", "services"}, {"endpoints", "endpoints"}} {
		if err := inspectCompatibleOptions(ctx, target, entry.table, entry.group, report); err != nil {
			return err
		}
	}
	if err := inspectCompatibleTLS(target, report); err != nil {
		return err
	}
	return inspectCompatibleAssignments(target, report, nodeOnly)
}

func inspectCompatibleAssignments(target *gorm.DB, report *CompatibilityReport, nodeOnly map[uint]bool) error {
	var inbounds []suicompat.Inbound
	if err := target.Find(&inbounds).Error; err != nil {
		return err
	}
	known := map[uint]bool{}
	for _, inbound := range inbounds {
		known[inbound.Id] = inbound.Enable
	}
	var clients []suicompat.Client
	if err := target.Order("id").Find(&clients).Error; err != nil {
		return err
	}
	for _, client := range clients {
		var ids []uint
		if len(client.Inbounds) == 0 {
			continue
		}
		if json.Unmarshal(client.Inbounds, &ids) != nil {
			delete(nodeOnly, client.Id)
			report.Errors = append(report.Errors, CompatibilityIssue{Code: "invalid_json", Table: "clients", ID: uint64(client.Id), Field: "inbounds"})
			continue
		}
		for _, id := range ids {
			enabled, exists := known[id]
			if exists && !enabled {
				continue
			}
			delete(nodeOnly, client.Id)
			if !exists {
				report.Errors = append(report.Errors, CompatibilityIssue{Code: "missing_inbound", Table: "clients", ID: uint64(client.Id), Field: "inbounds"})
				break
			}
		}
	}
	return nil
}

func compatibleCoreModule() bool {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	for _, dependency := range info.Deps {
		if strings.EqualFold(dependency.Path, "github.com/sagernet/sing-box") {
			return dependency.Version == suicompat.SingBoxVersion && dependency.Replace == nil
		}
	}
	return false
}

func inspectCompatibleOptions(ctx context.Context, target *gorm.DB, table, group string, report *CompatibilityReport) error {
	var rows []struct {
		ID      uint64
		Type    string
		Tag     string
		Options json.RawMessage
	}
	if err := target.Table(table).Order("id").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		var fields map[string]json.RawMessage
		if json.Unmarshal(row.Options, &fields) != nil || fields == nil {
			report.Errors = append(report.Errors, CompatibilityIssue{Code: "invalid_json", Table: table, ID: row.ID, Field: "options"})
			continue
		}
		protocol := row.Type
		if table == "endpoints" && protocol == "warp" {
			protocol = "wireguard"
		}
		fields["type"], _ = json.Marshal(protocol)
		fields["tag"], _ = json.Marshal(row.Tag)
		body, err := json.Marshal(map[string]any{group: []any{fields}})
		if err != nil {
			return err
		}
		checkCompatibleJSON(ctx, report, table, row.ID, "options", body)
		inspectExternalFiles(fields, table, row.ID, "options", report)
	}
	return nil
}

func checkCompatibleJSON(ctx context.Context, report *CompatibilityReport, table string, id uint64, field string, body []byte) {
	var parsed option.Options
	if err := parsed.UnmarshalJSONContext(ctx, body); err != nil {
		// Parser errors can quote a configuration value. Only expose location.
		report.Errors = append(report.Errors, CompatibilityIssue{Code: "unsupported_config", Table: table, ID: id, Field: field})
	}
}

func inspectCompatibleTLS(target *gorm.DB, report *CompatibilityReport) error {
	var profiles []suicompat.Tls
	if err := target.Order("id").Find(&profiles).Error; err != nil {
		return err
	}
	for _, profile := range profiles {
		inspectCompatibleTLSValue(uint64(profile.Id), "server", profile.Server, &option.InboundTLSOptions{}, report)
		inspectCompatibleTLSValue(uint64(profile.Id), "client", profile.Client, &option.OutboundTLSOptions{}, report)
	}
	for _, table := range []string{"inbounds", "services"} {
		var missing []struct{ ID uint64 }
		if err := target.Table(table).Select(table + ".id").Joins("LEFT JOIN tls ON tls.id = " + table + ".tls_id").Where(table + ".tls_id <> 0 AND tls.id IS NULL").Order(table + ".id").Scan(&missing).Error; err != nil {
			return err
		}
		for _, row := range missing {
			report.Errors = append(report.Errors, CompatibilityIssue{Code: "missing_tls", Table: table, ID: row.ID, Field: "tls_id"})
		}
	}
	return nil
}

func inspectCompatibleTLSValue(id uint64, field string, body json.RawMessage, supported any, report *CompatibilityReport) {
	if len(body) == 0 {
		return
	}
	var value any
	if json.Unmarshal(body, &value) != nil {
		report.Errors = append(report.Errors, CompatibilityIssue{Code: "invalid_json", Table: "tls", ID: id, Field: field})
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(supported); err != nil {
		report.Errors = append(report.Errors, CompatibilityIssue{Code: "unsupported_config", Table: "tls", ID: id, Field: field})
	}
	inspectExternalFiles(value, "tls", id, field, report)
}

func inspectExternalFiles(value any, table string, id uint64, path string, report *CompatibilityReport) {
	switch typed := value.(type) {
	case map[string]json.RawMessage:
		body, _ := json.Marshal(typed)
		var decoded any
		if json.Unmarshal(body, &decoded) == nil {
			inspectExternalFiles(decoded, table, id, path, report)
		}
	case map[string]any:
		for key, item := range typed {
			if name, ok := item.(string); ok && name != "" && externalFileField(key, path, name, typed) {
				report.Warnings = append(report.Warnings, CompatibilityIssue{Code: "external_file", Table: table, ID: id, Field: path + "." + key})
			}
			inspectExternalFiles(item, table, id, path+"."+key, report)
		}
	case []any:
		for index, item := range typed {
			inspectExternalFiles(item, table, id, fmt.Sprintf("%s[%d]", path, index), report)
		}
	}
}

func externalFileField(key, path, value string, object map[string]any) bool {
	if strings.HasSuffix(key, "_path") || key == "token_file" {
		return true
	}
	if key == "path" {
		return object["type"] == "local" || strings.HasSuffix(path, ".cache_file")
	}
	return key == "output" && strings.HasSuffix(path, ".log") && value != "stdout" && value != "stderr"
}
