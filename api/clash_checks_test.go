package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/service"
)

func TestClashChecksEditor(t *testing.T) {
	engine := loginEngine(t)
	s := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	const path = "/api/clash/checks?id=0"
	if sessionCall(engine, path, nil, nil, "").Code != http.StatusUnauthorized {
		t.Fatal("preview exposed outside panel session")
	}
	cookie := signIntoPanel(t, engine, "admin", "admin")
	res := sessionCall(engine, path, nil, cookie, "")
	report := sessionResponse(t, res, true).Obj.(map[string]any)
	if !strings.Contains(res.Header().Get("Cache-Control"), "no-store") || len(report) != 1 || report["status"] != "unavailable" {
		t.Fatal("expected a private status response for invalid IDs")
	}
	read := func() map[string]any {
		return sessionResponse(t, sessionCall(engine, settingsPath+"?editor=1", nil, cookie, ""), true).Obj.(map[string]any)
	}
	const key = service.ClashChecksKey
	initial := read()
	saved := initial["settings"].(map[string]any)
	stamp, err := json.Marshal(map[string]any{key: initial["settingsBase"].(map[string]any)[key]})
	if err != nil || saved[key] == nil {
		t.Fatal("missing initial check settings")
	}
	form := url.Values{"object": {"settings"}, "action": {"set"}, "settingsBase": {string(stamp)}}
	set := func(interval int) {
		raw, _ := json.Marshal(service.ClashChecks{Enabled: true, Interval: interval, Timeout: 5000})
		data, _ := json.Marshal(map[string]string{key: string(raw)})
		form.Set("data", string(data))
	}
	set(5)
	sessionResponse(t, sessionCall(engine, "/api/save", form, cookie, ""), false)
	set(60)
	sessionResponse(t, sessionCall(engine, "/api/save", form, cookie, ""), true)
	set(90)
	if sessionCall(engine, "/api/save", form, cookie, "").Code != http.StatusPreconditionFailed {
		t.Fatal("accepted a stale check schedule")
	}
	if s.SettingService.GetClashChecks().Interval != 60 || read()["settings"].(map[string]any)["subClashExt"] != saved["subClashExt"] {
		t.Fatal("wrong schedule or accidental template edit")
	}
}
