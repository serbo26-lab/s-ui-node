package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

// Match the editor's whitespace plus NEL. Physical CR/LF boundaries are handled separately.
const srSpace = `[\p{Z}\t\v\f\x{0085}\x{FEFF}]`

func srIsSpace(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' }

var (
	ErrShadowrocketSetting = errors.New("invalid Shadowrocket setting")
	ErrShadowrocketAddress = errors.New("invalid Shadowrocket subscription address")
	ErrShadowrocketCert    = errors.New("subscription certificate does not cover the public address")
	srSection              = regexp.MustCompile(`^` + srSpace + `*\[([^\]]+)\]` + srSpace + `*(?:(?:#|;|//).*)?$`)
	srUpdate               = regexp.MustCompile(`(?i)^` + srSpace + `*update-url` + srSpace + `*=` + srSpace + `*`)
	srComment              = regexp.MustCompile(srSpace + `(?:#|;|//)`)
)

func redactShadowrocketSettings(data json.RawMessage) json.RawMessage {
	var patch map[string]string
	if json.Unmarshal(data, &patch) != nil {
		return nil
	}
	_, rules := patch["subShadowrocketConf"]
	_, filter := patch[ShadowrocketFilterSetting]
	if !rules && !filter {
		return data
	}
	delete(patch, "subShadowrocketConf")
	delete(patch, ShadowrocketFilterSetting)
	filtered, _ := json.Marshal(patch)
	return filtered
}

// Edit only the value of an existing directive. Never parse a URL in the
// template as an instruction to fetch it. Keep byte offsets including the BOM.
func RenderShadowrocketRules(text, self string) (string, error) {
	if len(text) > 512<<10 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return "", ErrShadowrocketSetting
	}
	start, end, err := shadowrocketUpdateSpan(text)
	if err != nil {
		return "", err
	}
	if start < 0 || self == "" {
		return text, nil
	}
	return text[:start] + self + text[end:], nil
}

func shadowrocketUpdateSpan(text string) (int, int, error) {
	start, end := -1, 0
	general := false
	offset := len(text) - len(strings.TrimPrefix(text, "\ufeff"))
	for offset < len(text) {
		line, _, _ := strings.Cut(text[offset:], "\n")
		pos := offset
		offset += len(line) + 1
		line = strings.TrimSuffix(line, "\r")
		if strings.ContainsRune(line, '\r') {
			return 0, 0, ErrShadowrocketSetting
		}
		if section := srSection.FindStringSubmatch(line); section != nil {
			general = strings.EqualFold(strings.TrimFunc(section[1], srIsSpace), "General")
			continue
		}
		if !general {
			continue
		}
		prefix := srUpdate.FindStringIndex(line)
		if prefix == nil {
			continue
		}
		if start >= 0 {
			return 0, 0, errors.New("duplicate Shadowrocket update-url")
		}
		start = pos + prefix[1]
		value, err := shadowrocketUpdateValue(line[prefix[1]:])
		if err != nil {
			return 0, 0, err
		}
		end = start + len(value)
	}
	return start, end, nil
}

func shadowrocketUpdateValue(value string) (string, error) {
	if comment := srComment.FindStringIndex(value); comment != nil {
		value = value[:comment[0]]
	}
	value = strings.TrimRightFunc(value, srIsSpace)
	if value == "" || strings.HasPrefix(value, "#") || strings.HasPrefix(value, ";") || strings.HasPrefix(value, "//") {
		return "", errors.New("empty Shadowrocket update-url")
	}
	return value, nil
}

// RFC 6598 shared address space is not a public subscription destination.
var sharedAddressSpace = netip.PrefixFrom(netip.AddrFrom4([4]byte{100, 64, 0, 0}), 10)

func publicShadowrocketIP(v string) bool {
	ip, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(v, "["), "]"))
	if err != nil || ip.Zone() != "" || ip.Is4In6() || !ip.IsGlobalUnicast() || ip.IsPrivate() || sharedAddressSpace.Contains(ip) {
		return false
	}
	// URL brackets are reserved for IPv6 literals (see validShadowrocketHost).
	return !strings.ContainsAny(v, "[]") || (ip.Is6() && v == "["+ip.String()+"]")
}

type ShadowrocketSettings struct {
	Enabled  bool
	Template string
	Base     string
}

// No Host, X-Forwarded-Host, local bind address or node as fallback.
// Read the settings snapshot without creating defaults on a public GET.
func (s *SettingService) ShadowrocketSettings() (ShadowrocketSettings, error) {
	values := map[string]string{}
	keys := []string{"subURI", "subDomain", "subPath", "subPort", "subKeyFile", "subCertFile", "subShadowrocket", "subShadowrocketIP", "subShadowrocketConf"}
	for _, k := range keys {
		values[k] = defaultValueMap[k]
	}
	var rows []model.Setting
	if err := database.GetDB().Where("key IN ?", keys).Order("id").Find(&rows).Error; err != nil {
		return ShadowrocketSettings{}, err
	}
	for _, r := range rows {
		values[r.Key] = r.Value
	}
	cfg := ShadowrocketSettings{Enabled: values["subShadowrocket"] == "true", Template: values["subShadowrocketConf"]}
	if !cfg.Enabled {
		return cfg, nil
	}
	base, err := shadowrocketBase(values)
	cfg.Base = base
	return cfg, err
}

func checkShadowrocketOrigin(m map[string]string) error {
	if m["subDomain"] == "" && !publicShadowrocketIP(m["subShadowrocketIP"]) {
		return ErrShadowrocketAddress
	}
	if (m["subCertFile"] == "") != (m["subKeyFile"] == "") {
		return ErrShadowrocketCert
	}
	if strings.Contains(m["subDomain"], ":") && !publicShadowrocketIP(m["subDomain"]) {
		return ErrShadowrocketAddress
	}
	if strings.ContainsAny(m["subDomain"], "/?#@\\") || !strings.HasPrefix(m["subPath"], "/") {
		return ErrShadowrocketAddress
	}
	return nil
}

func validShadowrocketHost(u *url.URL) bool {
	if port := u.Port(); port != "" {
		if n, e := strconv.ParseUint(port, 10, 16); e != nil || n == 0 {
			return false
		}
	}
	if strings.Contains(u.Hostname(), ":") && !strings.HasPrefix(u.Host, "[") {
		return false
	}
	if strings.ContainsAny(u.Host, "[]") {
		if ip, e := netip.ParseAddr(u.Hostname()); e != nil || !ip.Is6() {
			return false
		}
	}
	if ip, e := netip.ParseAddr(u.Hostname()); e == nil && ip.IsUnspecified() {
		return false
	}
	return true
}

func shadowrocketBase(m map[string]string) (string, error) {
	explicit := m["subURI"] != ""
	if !explicit {
		if err := checkShadowrocketOrigin(m); err != nil {
			return "", err
		}
	}
	raw := finalSubscriptionURI(m["subShadowrocketIP"], m)
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || strings.ContainsAny(raw, "?#\\ \r\n\t") || strings.Contains(u.Host, "%") || strings.HasSuffix(u.Host, ":") || !validShadowrocketHost(u) {
		return "", ErrShadowrocketAddress
	}
	if !explicit && u.Scheme == "https" && !shadowrocketCertificate(m["subCertFile"], u.Hostname()) {
		return "", ErrShadowrocketCert
	}
	return strings.TrimRight(u.String(), "/") + "/", nil
}

func shadowrocketCertificate(file, host string) bool {
	data, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	return err == nil && cert.VerifyHostname(host) == nil
}

// The rules capability is bound to the row AND the current subscription ID.
// A recipient of a .conf file must not learn the URL for the proxy list.
func (s *SettingService) ShadowrocketRuleID(client *model.Client) (string, error) {
	secret, err := s.getString("secret")
	if err != nil || len(secret) == 0 {
		return "", ErrShadowrocketSetting
	}
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "s-ui/shadowrocket/rules/v1\x00%d\x00%d\x00%s", client.Id, client.CreatedAt, client.Name)
	return strconv.FormatUint(uint64(client.Id), 10) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
