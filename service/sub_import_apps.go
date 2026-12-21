package service

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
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
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, " \t\r\n\\")
}

func (app ImportApp) valid(name string) bool {
	for _, link := range []string{app.Android, app.IOS, app.Windows, app.MacOS, app.Linux, app.More, app.US, app.KZ} {
		if link != "" && !validDownload(link) {
			return false
		}
	}
	launch, err := url.Parse(app.Launch)
	return err == nil && launch.Scheme == map[string]string{"happ": "happ", "clash": "clashmi"}[name] &&
		launch.Host != "" && launch.User == nil &&
		strings.Count(app.Launch, "{url}")+strings.Count(app.Launch, "{encoded}") == 1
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
