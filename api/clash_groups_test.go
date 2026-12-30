package api

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/service"
)

func TestRejectClashGroupCycleOnSave(t *testing.T) {
	engine := loginEngine(t)
	s := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	cookie := signIntoPanel(t, engine, "admin", "admin")
	read := func() map[string]any {
		return sessionResponse(t, sessionCall(engine, settingsPath+"?editor=1", nil, cookie, ""), true).Obj.(map[string]any)
	}
	save := func(patch map[string]string, guarded, success bool) {
		t.Helper()
		data, err := json.Marshal(patch)
		if err != nil {
			t.Fatal(err)
		}
		form := url.Values{"object": {"settings"}, "action": {"set"}, "data": {string(data)}}
		if guarded {
			base := read()["settingsBase"].(map[string]any)
			keys := map[string]any{}
			for k := range patch {
				keys[k] = base[k]
			}
			raw, err := json.Marshal(keys)
			if err != nil {
				t.Fatal(err)
			}
			form.Set("settingsBase", string(raw))
		}
		result := sessionResponse(t, sessionCall(engine, "/api/save", form, cookie, ""), success)
		if !success && result.Msg != "save: clash_group_cycle" {
			t.Fatalf("unexpected error: %s", result.Msg)
		}
	}
	const key = "subClashExt"
	const valid = "rules: ['DST-PORT,/80,DIRECT', 'MATCH,Proxy']"
	const invalid = "proxy-groups: [{name: A, proxies: [B]}, {name: B, proxies: [A]}]"
	save(map[string]string{key: valid, "subClashSprtAll": "false"}, true, true)
	for _, guarded := range []bool{false, true} {
		save(map[string]string{key: invalid, "subClashSprtAll": "true"}, guarded, false)
		current := read()["settings"].(map[string]any)
		if current[key] != valid || current["subClashSprtAll"] != "false" {
			t.Fatal("failed save changed settings")
		}
	}
	save(map[string]string{key: "proxy-groups: [{name: all, proxies: [all]}]", "subClashSprtAll": "true"}, true, true)
	save(map[string]string{"subClashSprtAll": "false"}, true, false)
	save(map[string]string{key: valid, "subClashSprtAll": "false"}, true, true)
}
