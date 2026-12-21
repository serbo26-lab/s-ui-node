package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
)

func TestShadowrocketEditorAccessAndConflicts(t *testing.T) {
	engine := loginEngine(t)
	s := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	const links = "/api/shadowrocket/links?id=1"
	if status := sessionCall(engine, links, nil, nil, "").Code; status != http.StatusUnauthorized {
		t.Fatalf("links not protected: %d", status)
	}
	admin := signIntoPanel(t, engine, "admin", "admin")
	read := func() map[string]any {
		return sessionResponse(t, sessionCall(engine, settingsPath+"?editor=1", nil, admin, ""), true).Obj.(map[string]any)
	}
	const key = "subShadowrocketConf"
	first := read()
	if first["settings"].(map[string]any)[key] != "" {
		t.Fatal("unexpected template")
	}
	guard, _ := json.Marshal(map[string]any{key: first["settingsBase"].(map[string]any)[key]})
	conf := "\ufeff[General]\r\nupdate-url = https://synthetic.invalid/old\r\n[Rule]\r\nFINAL,PROXY  \r\n\r\n"
	patch, _ := json.Marshal(map[string]string{key: conf})
	form := url.Values{"object": {"settings"}, "action": {"set"}, "settingsBase": {string(guard)}, "data": {string(patch)}}
	sessionResponse(t, sessionCall(engine, "/api/save", form, admin, ""), true)
	form.Set("data", `{"subShadowrocketConf":"[Rule]\nFINAL,REJECT"}`)
	if sessionCall(engine, "/api/save", form, admin, "").Code != http.StatusPreconditionFailed {
		t.Fatal("stale edit accepted")
	}
	if current := read()["settings"].(map[string]any); current[key] != conf || current["subClashExt"] != first["settings"].(map[string]any)["subClashExt"] {
		t.Fatal("settings changed")
	}
	var changes []model.Changes
	if err := database.GetDB().Where("key = ?", "settings").Find(&changes).Error; err != nil || len(changes) != 1 || strings.Contains(string(changes[0].Obj), "synthetic") {
		t.Fatal("unexpected change history")
	}
	reply := sessionCall(engine, links, nil, admin, "")
	if !strings.Contains(reply.Header().Get("Cache-Control"), "no-store") || !strings.Contains(reply.Body.String(), "disabled") {
		t.Fatal("expected private preview")
	}
}
