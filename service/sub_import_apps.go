package service

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

//go:embed sub_import_apps.json
var defaultImportApps string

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

func (app ImportApp) valid(name string) bool {
	for _, link := range []string{app.Android, app.IOS, app.Windows, app.MacOS, app.Linux, app.More, app.US, app.KZ} {
		if link != "" && !validDownload(link) {
			return false
		}
	}
	return validLaunch(name, app.Launch)
}

// Only accept app actions that import a subscription. Keep the URL in its
// designated argument so it cannot become a title or a second query value.
func validLaunch(name, pattern string) bool {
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

func parseImportApps(raw string) (map[string]ImportApp, error) {
	var apps map[string]ImportApp
	if json.Unmarshal([]byte(raw), &apps) != nil || len(apps) != 2 || !apps["clash"].valid("clash") || !apps["happ"].valid("happ") {
		return nil, errors.New("invalid subImportApps catalog")
	}
	return apps, nil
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
	apps, err := parseImportApps(raw)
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
	for _, name := range []string{"clash", "happ"} {
		if _, enabled := apps[name]; enabled {
			formats = append(formats, name)
		}
	}
	return formats
}
