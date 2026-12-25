package service

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

//go:embed sub_import_apps.json
var defaultImportApps string

const (
	ShadowrocketApp  = "shadowrocket"
	ShadowrocketJune = "shadowrocket://add/sub://{base64}?remarks={remarks}"
)

var importOrder = [...]string{"clash", "happ", ShadowrocketApp}
var errImportCatalog = errors.New("invalid subImportApps catalog")

type ImportApp struct {
	Disabled bool
	Launch   string
	Android  string
	IOS      string
	Windows  string
	MacOS    string
	Linux    string
	More     string
	US       string
	KZ       string
}

func validDownload(raw string) bool {
	return !strings.ContainsAny(raw, "{}<>\"") && validLegacyDownload(raw)
}

func validLegacyDownload(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		strings.Contains(raw, "\\") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
	}
	_, err = url.PathUnescape(raw)
	return err == nil
}

func (app ImportApp) valid(name string, downloadOK func(string) bool) bool {
	for _, link := range []string{app.Android, app.IOS, app.Windows, app.MacOS, app.Linux, app.More, app.US, app.KZ} {
		if link != "" && !downloadOK(link) {
			return false
		}
	}
	return validLaunch(name, app.Launch)
}

// Only accept app actions that import a subscription. Keep the URL in its
// designated argument so it cannot become a title or a second query value.
func validLaunch(name, pattern string) bool {
	if name == ShadowrocketApp {
		return pattern == "shadowrocket://add/{url}" || pattern == ShadowrocketJune
	}
	if name == "happ" {
		return pattern == "happ://add/{url}"
	}
	query, ok := strings.CutPrefix(pattern, "clashmi://install-config?")
	if !ok || name != "clash" || strings.ContainsAny(query, "# \t\r\n\\") {
		return false
	}
	seen := make(map[string]bool)
	for _, pair := range strings.Split(query, "&") {
		key, value, found := strings.Cut(pair, "=")
		if !found || seen[key] || !validLaunchOption(key, value) {
			return false
		}
		seen[key] = true
	}
	return seen["url"]
}

func validLaunchOption(key, value string) bool {
	switch key {
	case "url":
		return value == "{encoded}"
	case "name":
		label, err := url.QueryUnescape(value)
		return err == nil && strings.TrimSpace(label) != "" && !strings.ContainsAny(label, "{}\r\n")
	case "overwrite":
		return value == "true" || value == "false"
	}
	return false
}

// DefaultImportApps supplies the settings editor with the same catalog as a fresh install.
func DefaultImportApps() string {
	return defaultImportApps
}

// A saved two-app catalog predates Shadowrocket. Complete it in memory
// without writing defaults into the database or changing editor stamps.
func parseImportApps(raw string) (map[string]ImportApp, error) {
	var apps map[string]ImportApp
	if json.Unmarshal([]byte(raw), &apps) != nil || len(apps) < 2 || len(apps) > len(importOrder) {
		return nil, errImportCatalog
	}
	if _, present := apps[ShadowrocketApp]; !present && len(apps) == 2 {
		var defaults map[string]ImportApp
		if json.Unmarshal([]byte(defaultImportApps), &defaults) != nil {
			return nil, errImportCatalog
		}
		apps[ShadowrocketApp] = defaults[ShadowrocketApp]
	}
	for _, name := range importOrder {
		if !apps[name].valid(name, validDownload) {
			return nil, errImportCatalog
		}
	}
	return apps, nil
}

var legacyDownloadEscapes = strings.NewReplacer("{", "%7B", "}", "%7D", "<", "%3C", ">", "%3E", "\"", "%22")

func validLegacyCatalog(raw string) bool {
	var apps map[string]ImportApp
	return json.Unmarshal([]byte(raw), &apps) == nil && len(apps) == 2 &&
		apps["clash"].valid("clash", validLegacyDownload) && apps["happ"].valid("happ", validLegacyDownload)
}

func escapeLegacyDownloads(entry map[string]json.RawMessage) {
	for key, field := range entry {
		switch strings.ToLower(key) {
		case "android", "ios", "windows", "macos", "linux", "more", "us", "kz":
			var link string
			if json.Unmarshal(field, &link) == nil && strings.ContainsAny(link, "{}<>\"") && validLegacyDownload(link) {
				entry[key], _ = json.Marshal(legacyDownloadEscapes.Replace(link))
			}
		}
	}
}

// Only a stored two-app catalog can predate the stricter download rules.
// Escape literal characters in its old HTTPS links, never in launch actions
// or incoming patches. Revalidate the whole result before using either view.
func readImportApps(raw string) (map[string]ImportApp, string, error) {
	apps, err := parseImportApps(raw)
	if err == nil {
		return apps, raw, nil
	}
	var old map[string]map[string]json.RawMessage
	if !validLegacyCatalog(raw) || json.Unmarshal([]byte(raw), &old) != nil {
		return nil, raw, err
	}
	escapeLegacyDownloads(old["clash"])
	escapeLegacyDownloads(old["happ"])
	encoded, err := json.Marshal(old)
	if err != nil {
		return nil, raw, err
	}
	view := string(encoded)
	apps, err = parseImportApps(view)
	if err != nil {
		return nil, raw, err
	}
	return apps, view, nil
}

// EditorImportApps keeps the new app virtual until the operator edits it.
func EditorImportApps(raw string) string {
	_, view, _ := readImportApps(raw)
	return view
}

// Older editors may still submit only Happ and Clash Mi. Preserve any
// operator-specified Shadowrocket entry, especially an explicit opt-out.
func importCatalogPatch(tx *gorm.DB, raw string) (string, error) {
	apps, err := parseImportApps(raw)
	if err != nil {
		return "", err
	}
	var patch map[string]json.RawMessage
	if err = json.Unmarshal([]byte(raw), &patch); err != nil || patch[ShadowrocketApp] != nil {
		return raw, err
	}
	var setting model.Setting
	if err = tx.Where("key = ?", "subImportApps").Limit(1).Find(&setting).Error; err != nil {
		return "", err
	}
	if setting.Value == "" {
		return raw, nil
	}
	current, _, err := readImportApps(setting.Value)
	if err != nil {
		return "", err
	}
	if current[ShadowrocketApp] == apps[ShadowrocketApp] {
		return raw, nil
	}
	var stored map[string]json.RawMessage
	if err = json.Unmarshal([]byte(setting.Value), &stored); err != nil {
		return "", errImportCatalog
	}
	patch[ShadowrocketApp] = stored[ShadowrocketApp]
	result, err := json.Marshal(patch)
	return string(result), err
}

// EnabledImportApps is shared by the public route and authenticated capability discovery.
func (s *SettingService) EnabledImportApps() (map[string]ImportApp, error) {
	enabled, err := s.getBool("subImportEnabled")
	if !enabled || err != nil {
		return nil, err
	}
	raw, err := s.getString("subImportApps")
	if err != nil {
		return nil, err
	}
	apps, _, err := readImportApps(raw)
	for name, app := range apps {
		if app.Disabled {
			delete(apps, name)
		}
	}
	return apps, err
}

// Invalid catalog data disables import without breaking ordinary subscriptions.
func (s *SettingService) ImportFormats() []string {
	formats := []string{}
	apps, err := s.EnabledImportApps()
	if err != nil {
		return formats
	}
	if _, enabled := apps[ShadowrocketApp]; enabled {
		cfg, err := s.ShadowrocketSettings()
		if err != nil || !cfg.Enabled {
			delete(apps, ShadowrocketApp)
		}
	}
	for _, name := range importOrder {
		if _, enabled := apps[name]; enabled {
			formats = append(formats, name)
		}
	}
	return formats
}
