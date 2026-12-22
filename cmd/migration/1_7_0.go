package migration

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/database/model"

	"gorm.io/gorm"
)

// migrateTo170 moves the route rules, the DNS servers and the DNS rules out of the
// stored base config into tables of their own, where the panel edits them one
// at a time the way it edits outbounds. The base config keeps everything else
// in its dns and route sections.
//
// Re-runnable: the lists are taken out of the config as they are moved, so a
// second run finds nothing left to move. Rows that are already in the tables,
// from a build that had them before this ran, stay, after the moved ones.
func migrateTo170(tx *gorm.DB) error {
	if err := tx.AutoMigrate(&model.RouteRule{}, &model.DnsServer{}, &model.DnsRule{}); err != nil {
		return err
	}
	value, exists, err := readSetting(tx, "config")
	if err != nil || !exists {
		return err
	}
	var root map[string]json.RawMessage
	if err = json.Unmarshal([]byte(value), &root); err != nil {
		return errors.New("settings.config: expected an object")
	}
	dns, err := configSection(root, "dns")
	if err != nil {
		return err
	}
	route, err := configSection(root, "route")
	if err != nil {
		return err
	}
	servers, err := takeList(dns, "dns", "servers")
	if err != nil {
		return err
	}
	dnsRules, err := takeList(dns, "dns", "rules")
	if err != nil {
		return err
	}
	routeRules, err := takeList(route, "route", "rules")
	if err != nil {
		return err
	}

	if servers == nil && dnsRules == nil && routeRules == nil {
		return nil
	}

	movedServers, err := moveDnsServers(tx, servers)
	if err != nil {
		return err
	}
	if err = moveRules(tx, "route_rules", routeRules); err != nil {
		return err
	}
	if err = moveRules(tx, "dns_rules", dnsRules); err != nil {
		return err
	}

	if err = writeBaseConfig(tx, root, dns, route); err != nil {
		return err
	}
	fmt.Printf("routing: staged %d route rule(s), %d DNS server(s) and %d DNS rule(s) in their own tables\n",
		len(routeRules), movedServers, len(dnsRules))
	return nil
}

func writeBaseConfig(tx *gorm.DB, root, dns, route map[string]json.RawMessage) error {
	if err := putSection(root, "dns", dns); err != nil {
		return err
	}
	if err := putSection(root, "route", route); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	return writeSetting(tx, "config", string(encoded))
}

// Null and absent sections have no lists. Preserve their representation
// when moving a list out of another section.
func configSection(root map[string]json.RawMessage, key string) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if raw, ok := root[key]; ok && json.Unmarshal(raw, &obj) != nil {
		return nil, fmt.Errorf("settings.config.%s: expected an object", key)
	}
	return obj, nil
}

func putSection(root map[string]json.RawMessage, key string, obj map[string]json.RawMessage) error {
	if obj == nil {
		return nil
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	root[key] = encoded
	return nil
}

// Validate every entry before removing a list. A malformed list left
// behind in the base config would be hidden by the new runtime tables.
func takeList(obj map[string]json.RawMessage, section, key string) ([]json.RawMessage, error) {
	raw, ok := obj[key]
	if !ok || string(raw) == "null" {
		return nil, nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("settings.config.%s.%s: expected a list", section, key)
	}
	for i, item := range list {
		if jsontext.Value(item).Kind() != '{' {
			return nil, fmt.Errorf("settings.config.%s.%s[%d]: expected an object", section, key, i)
		}
	}
	delete(obj, key)
	return list, nil
}

// moveRules inserts the rules ahead of any rows the table already holds,
// keeping their order.
func moveRules(tx *gorm.DB, table string, rules []json.RawMessage) error {
	if len(rules) == 0 {
		return nil
	}
	if err := tx.Exec("UPDATE "+table+" SET position = position + ?", len(rules)).Error; err != nil {
		return err
	}
	for i, rule := range rules {
		if err := insertRoutingRow(tx.Exec("INSERT INTO "+table+" (name, position, rule) VALUES (?, ?, ?)", "", i, []byte(rule))); err != nil {
			return err
		}
	}
	return nil
}

func insertRoutingRow(result *gorm.DB) error {
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("routing: row was not inserted")
	}
	return nil
}

// An existing row can stand in for the source only when both definitions
// agree. This also covers a collision with a tag inferred from the index.
func moveDnsServers(tx *gorm.DB, servers []json.RawMessage) (int, error) {
	moved := 0
	for i, raw := range servers {
		server, err := dnsServerFromConfig(raw, i)
		if err != nil {
			return 0, fmt.Errorf("settings.config.dns.servers[%d]: %w", i, err)
		}
		found, err := existingDNSDefinition(tx, server)
		if err != nil {
			return 0, fmt.Errorf("settings.config.dns.servers[%d]: %w", i, err)
		}
		if found {
			continue
		}
		if err := insertRoutingRow(tx.Exec("INSERT INTO dns_servers (type, tag, options) VALUES (?, ?, ?)", server.Type, server.Tag, []byte(server.Options))); err != nil {
			return 0, err
		}
		moved++
	}
	return moved, nil
}

func dnsServerFromConfig(raw json.RawMessage, index int) (model.DnsServer, error) {
	var fields map[string]json.RawMessage
	var server model.DnsServer
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return server, errors.New("expected a DNS server object")
	}
	for key, target := range map[string]*string{"type": &server.Type, "tag": &server.Tag} {
		if value, ok := fields[key]; ok && (jsontext.Value(value).Kind() != '"' || json.Unmarshal(value, target) != nil) {
			return server, fmt.Errorf("expected a string for %s", key)
		}
		delete(fields, key)
	}
	if strings.TrimSpace(server.Type) == "" {
		// Older sing-box configurations used an address without a type.
		var address string
		if json.Unmarshal(fields["address"], &address) != nil || strings.TrimSpace(address) == "" {
			return server, errors.New("missing DNS type or legacy address")
		}
	}
	if server.Tag == "" {
		server.Tag = strconv.Itoa(index)
	}
	// A panel row id is local metadata, never a sing-box option.
	if id, ok := fields["id"]; ok {
		var n uint
		if json.Unmarshal(id, &n) != nil {
			return server, errors.New("invalid DNS row id")
		}
		delete(fields, "id")
	}
	encoded, err := json.MarshalIndent(fields, "", "  ")
	server.Options = encoded
	return server, err
}

func existingDNSDefinition(tx *gorm.DB, server model.DnsServer) (bool, error) {
	var existing []model.DnsServer
	if err := tx.Raw("SELECT type, CAST(options AS BLOB) AS options FROM dns_servers WHERE tag = ? LIMIT 2", server.Tag).Scan(&existing).Error; err != nil {
		return false, err
	}
	if len(existing) == 0 {
		return false, nil
	}
	if len(existing) != 1 || existing[0].Type != server.Type || !sameDNSOptions(existing[0].Options, server.Options) {
		return false, errors.New("conflicting definitions for the same DNS tag")
	}
	return true, nil
}

// Ignore object key order, but do not round high precision numbers.
func sameDNSOptions(stored, incoming json.RawMessage) bool {
	if len(stored) == 0 {
		stored = json.RawMessage("{}")
	}
	if !jsontext.Value(stored).IsValid() {
		return false
	}
	if jsontext.Value(stored).Kind() == 'n' {
		stored = json.RawMessage("{}")
	}
	left, err := decodeDNSOptions(stored)
	if err != nil {
		return false
	}
	right, err := decodeDNSOptions(incoming)
	return err == nil && reflect.DeepEqual(left, right)
}

func decodeDNSOptions(raw json.RawMessage) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var fields map[string]any
	err := decoder.Decode(&fields)
	return fields, err
}
