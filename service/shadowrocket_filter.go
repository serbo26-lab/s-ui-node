package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

const ShadowrocketFilterSetting = "subShadowrocketFilter"

// Only enabled policies carry this private marker. A missing policy on an
// upgrade means "off", while losing a previously active row must fail closed.
const activeShadowrocketFilter = "shadowrocketFilterActive"
const defaultShadowrocketFilter = `{"version":1,"enabled":false,"allow":[]}`

var ErrShadowrocketFilter = errors.New("shadowrocket_filter_invalid")

type ShadowrocketFilter struct {
	Version int                  `json:"version"`
	Enabled bool                 `json:"enabled"`
	Allow   []ShadowrocketPermit `json:"allow"`
}

// Equality is intentional. All fields must match one approved connection.
type ShadowrocketPermit struct {
	Source    string `json:"source"`
	Protocol  string `json:"protocol"`
	Transport string `json:"transport"`
	TLS       string `json:"tls"`
	Role      string `json:"role"`
	Endpoint  string `json:"endpoint"`
	Signature string `json:"signature"`
	Profile   uint   `json:"profile,omitempty"`
}

// Use an independent key domain without calling GetSecret, which may persist
// settings. Reading a subscription must not create or rotate a secret.
func (s *SettingService) ShadowrocketFilterKey() ([]byte, error) {
	secret, err := s.getString("secret")
	if err != nil || len(secret) == 0 {
		return nil, ErrShadowrocketSetting
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("s-ui/shadowrocket/filter/v1"))
	return mac.Sum(nil), nil
}

func ReadShadowrocketFilter(db *gorm.DB) (ShadowrocketFilter, error) {
	var rows []*model.Setting
	if err := db.Where("key IN ?", []string{ShadowrocketFilterSetting, activeShadowrocketFilter}).Limit(3).Find(&rows).Error; err != nil {
		return ShadowrocketFilter{}, err
	}
	return storedShadowrocketFilter(rows)
}

func storedShadowrocketFilter(rows []*model.Setting) (ShadowrocketFilter, error) {
	var policy *model.Setting
	required := false
	for _, row := range rows {
		switch row.Key {
		case activeShadowrocketFilter:
			if required || row.Value != "1" {
				return ShadowrocketFilter{}, ErrShadowrocketFilter
			}
			required = true
		case ShadowrocketFilterSetting:
			if policy != nil {
				return ShadowrocketFilter{}, ErrShadowrocketFilter
			}
			policy = row
		}
	}
	return decodeStoredShadowrocketFilter(policy, required)
}

func decodeStoredShadowrocketFilter(policy *model.Setting, required bool) (ShadowrocketFilter, error) {
	if policy == nil && !required {
		return ShadowrocketFilter{Version: 1, Allow: []ShadowrocketPermit{}}, nil
	}
	if policy == nil {
		return ShadowrocketFilter{}, ErrShadowrocketFilter
	}
	f, err := ParseShadowrocketFilter(policy.Value)
	if err != nil || (required && !f.Enabled) {
		return ShadowrocketFilter{}, ErrShadowrocketFilter
	}
	return f, nil
}

// Preserve the raw settings stamp until the next explicit edit. On a
// malformed or ambiguous restore don't serve opaque, possibly sensitive
// contents to the editor and don't reinterpret them as a disabled policy.
func exposeShadowrocketFilter(rows []*model.Setting, settings map[string]string) {
	if _, err := storedShadowrocketFilter(rows); err != nil {
		settings[ShadowrocketFilterSetting] = ""
	}
}

func saveShadowrocketFilter(tx *gorm.DB, f ShadowrocketFilter) error {
	encoded, err := json.Marshal(f)
	if err != nil {
		return err
	}
	// The marker and policy must change together even for callers without
	// an enclosing config transaction.
	return tx.Transaction(func(db *gorm.DB) error {
		if _, err := ReadShadowrocketFilter(db); err != nil {
			return err
		}
		if err := writeSetting(db, ShadowrocketFilterSetting, string(encoded)); err != nil {
			return err
		}
		if f.Enabled {
			return writeSetting(db, activeShadowrocketFilter, "1")
		}
		return db.Where("key = ?", activeShadowrocketFilter).Delete(&model.Setting{}).Error
	})
}

// Verify exact member names before decoding. The normal Go struct decoder
// accepts case aliases, repeated keys and null for scalar fields.
func filterObject(raw string, fields map[string]any) bool {
	d := json.NewDecoder(strings.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		dst := fields[name]
		if err != nil || !ok || dst == nil {
			return false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil || string(value) == "null" || json.Unmarshal(value, dst) != nil {
			return false
		}
		delete(fields, name)
	}
	return true
}

func ParseShadowrocketFilter(raw string) (ShadowrocketFilter, error) {
	var f ShadowrocketFilter
	var entries []json.RawMessage
	fields := map[string]any{"version": &f.Version, "enabled": &f.Enabled, "allow": &entries}
	if len(raw) > 512<<10 || !utf8.ValidString(raw) || !json.Valid([]byte(raw)) || !filterObject(raw, fields) || len(fields) != 0 || f.Version != 1 {
		return ShadowrocketFilter{}, ErrShadowrocketFilter
	}
	seen := make(map[ShadowrocketPermit]bool, len(entries))
	f.Allow = make([]ShadowrocketPermit, 0, len(entries))
	for _, entry := range entries {
		p, ok := parseShadowrocketPermit(entry)
		if !ok || seen[p] {
			return ShadowrocketFilter{}, ErrShadowrocketFilter
		}
		f.Allow = append(f.Allow, p)
		seen[p] = true
	}
	return f, nil
}

func parseShadowrocketPermit(raw json.RawMessage) (ShadowrocketPermit, bool) {
	var p ShadowrocketPermit
	fields := map[string]any{
		"source": &p.Source, "protocol": &p.Protocol, "transport": &p.Transport, "tls": &p.TLS,
		"role": &p.Role, "endpoint": &p.Endpoint, "signature": &p.Signature, "profile": &p.Profile,
	}
	if !filterObject(string(raw), fields) {
		return p, false
	}
	_, omitted := fields["profile"]
	if (p.Role == "exit" && omitted) || (p.Role != "exit" && !omitted) {
		return p, false
	}
	delete(fields, "profile")
	return p, len(fields) == 0 && p.Valid()
}

var (
	filterDigest    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	filterProtocol  = regexp.MustCompile(`^(vless|vmess|ss|snell|socks5|http|tuic|trojan|anytls|hysteria|hysteria2|wireguard)$`)
	filterTransport = regexp.MustCompile(`^(tcp|ws|httpupgrade|grpc|http|udp|quic|h2)$`)
	filterTLS       = regexp.MustCompile(`^(none|tls|reality|insecure)$`)
	filterHost      = regexp.MustCompile(`^[A-Za-z0-9_-]+(?:[.][A-Za-z0-9_-]+)*[.]?$`)
)

func filterID(v string) bool {
	id, err := strconv.ParseUint(v, 10, min(53, strconv.IntSize))
	return err == nil && id > 0 && strconv.FormatUint(id, 10) == v
}

func filterSource(value string) string {
	kind, id, _ := strings.Cut(value, ".")
	switch kind {
	case "node":
		node, inbound, _ := strings.Cut(id, ".")
		if filterID(node) && filterID(inbound) {
			return kind
		}
	case "warp", "local":
		if filterID(id) {
			return kind
		}
	case "external", "sub", "personal":
		if filterDigest.MatchString(id) {
			return kind
		}
	}
	return ""
}

func filterEndpoint(value string) bool {
	host, port, err := net.SplitHostPort(value)
	if err != nil || net.JoinHostPort(host, port) != value {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
		return false
	}
	if ip, e := netip.ParseAddr(host); e == nil {
		return !ip.IsUnspecified() && ip.Zone() == ""
	}
	return len(host) <= 254 && filterHost.MatchString(host)
}

// Valid checks the shared editor and storage contract for a single row.
func (p ShadowrocketPermit) Valid() bool {
	if !filterProtocol.MatchString(p.Protocol) || !filterTransport.MatchString(p.Transport) || !filterTLS.MatchString(p.TLS) ||
		!filterDigest.MatchString(p.Signature) || !filterEndpoint(p.Endpoint) {
		return false
	}
	source := filterSource(p.Source)
	switch p.Role {
	case "direct":
		if source == "personal" {
			return p.Profile == 0 && p.Protocol == "wireguard" && p.Transport == "udp" && p.TLS == "none"
		}
		return source != "" && source != "warp"
	case "exit":
		return (source == "node" || source == "local") && p.Profile > 0 && uint64(p.Profile) < 1<<53 && p.Protocol == "vless" && p.Transport == "ws" && p.TLS == "none"
	case "hop", "standalone":
		return source == "warp" && p.Protocol == "wireguard" && p.Transport == "udp" && p.TLS == "none"
	}
	return false
}
