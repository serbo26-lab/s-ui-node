package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/warp"
)

func TestShadowrocketConditionalBindingAPIs(t *testing.T) {
	engine := loginEngine(t)
	s := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	const key = warp.ShadowrocketWarpOnlyChainSetting
	const existing = `[{"profile_id":1,"node_id":7}]`
	if err := database.GetDB().Create(&model.Setting{Key: key, Value: existing}).Error; err != nil {
		t.Fatal(err)
	}
	admin := signIntoPanel(t, engine, "admin", "admin")
	token := sessionResponse(t, sessionCall(engine, "/api/addToken", url.Values{"expiry": {"0"}}, admin, ""), true).Obj.(string)
	const guarded = tokenSettingsPath + "?settingsBase=1"
	read := func() map[string]any {
		return sessionResponse(t, sessionCall(engine, guarded, nil, nil, token), true).Obj.(map[string]any)
	}
	version := read()["settingsBase"].(map[string]any)[key]
	if version != service.ConfigStamp(existing) {
		t.Fatal("missing v2 stamp")
	}
	form := url.Values{"object": {"settings"}, "action": {"set"}, "data": {`{"subShadowrocketWarpOnlyChains":"[]"}`}}
	const v2save = "/apiv2/save"
	if sessionCall(engine, v2save, form, nil, token).Code != http.StatusPreconditionFailed {
		t.Fatal("unstamped removal allowed")
	}
	base, err := json.Marshal(map[string]any{key: version})
	if err != nil {
		t.Fatal(err)
	}
	form.Set("settingsBase", string(base))
	sessionResponse(t, sessionCall(engine, v2save, form, nil, token), true)
	if read()["settings"].(map[string]any)[key] != "[]" {
		t.Fatal("v2 edit lost")
	}
	if sessionCall(engine, v2save, form, nil, token).Code != http.StatusPreconditionFailed {
		t.Fatal("stale token edit accepted")
	}
	if sessionCall(engine, "/api/save", form, admin, "").Code != http.StatusPreconditionFailed {
		t.Fatal("stale browser edit accepted")
	}
}
