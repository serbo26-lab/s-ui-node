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

func TestSettingsEditorAndLegacySessions(t *testing.T) {
	engine := loginEngine(t)
	s := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	admin := signIntoPanel(t, engine, "admin", "admin")
	legacy := sessionCall(engine, settingsPath, nil, admin, "")
	sessionResponse(t, legacy, true)
	if strings.Contains(legacy.Body.String(), "settingsBase") {
		t.Fatal("legacy settings response changed")
	}
	read := func() map[string]any {
		t.Helper()
		response := sessionCall(engine, settingsPath+"?editor=1", nil, admin, "")
		if !strings.Contains(response.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("editor response may be cached")
		}
		return sessionResponse(t, response, true).Obj.(map[string]any)
	}
	start := read()
	stamps := checkEditorMetadata(t, start)
	const age = "sessionMaxAge"
	const traffic = "trafficAge"
	const savePath = "/api/save"
	form := url.Values{"object": {"settings"}, "action": {"set"}, "data": {`{"sessionMaxAge":"27"}`}}
	sessionResponse(t, sessionCall(engine, savePath, form, admin, ""), true)
	base := func(keys ...string) string {
		fields := make(map[string]any)
		for _, k := range keys {
			fields[k] = stamps[k]
		}
		data, _ := json.Marshal(fields)
		return string(data)
	}
	form.Set("settingsBase", base(traffic))
	form.Set("data", `{"trafficAge":"38"}`)
	written := sessionResponse(t, sessionCall(engine, savePath, form, admin, ""), true).Obj.(map[string]any)
	if checkEditorMetadata(t, written)[traffic] == stamps[traffic] {
		t.Fatal("a successful write did not refresh the stamps")
	}
	form.Set("data", `{"sessionMaxAge":"35","subUpdates":"24"}`)
	for _, guard := range []string{"", base(age, "subUpdates")} {
		form.Set("settingsBase", guard)
		rejected := sessionCall(engine, savePath, form, admin, "")
		var response Msg
		if rejected.Code != http.StatusPreconditionFailed || json.Unmarshal(rejected.Body.Bytes(), &response) != nil ||
			response.Success || response.Msg != "settings_conflict" || response.Obj != nil {
			t.Fatal("expected a conflict with no data")
		}
	}
	current := read()["settings"].(map[string]any)
	if current[age] != "27" || current[traffic] != "38" || current["subUpdates"] != start["settings"].(map[string]any)["subUpdates"] {
		t.Fatal("stale patch was applied wholly or in part")
	}
	tokenReply := sessionCall(engine, "/api/addToken", url.Values{"expiry": {"0"}}, admin, "")
	token := sessionResponse(t, tokenReply, true).Obj.(string)
	tokenRead := sessionCall(engine, tokenSettingsPath+"?editor=1", nil, nil, token)
	sessionResponse(t, tokenRead, true)
	if strings.Contains(tokenRead.Body.String(), "settingsBase") {
		t.Fatal("token settings response changed")
	}
}

func checkEditorMetadata(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	if data["subImportDefaults"] != service.DefaultImportApps() {
		t.Fatal("missing import defaults")
	}
	stamps := data["settingsBase"].(map[string]any)
	if stamps["secret"] != nil || stamps["config"] != nil || stamps["warpChains"] == nil || stamps["subImportApps"] == nil || stamps["subImportEnabled"] == nil {
		t.Fatal("wrong editor field set")
	}

	return stamps
}
