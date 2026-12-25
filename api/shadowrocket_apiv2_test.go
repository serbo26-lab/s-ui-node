package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/sub"
)

func TestShadowrocketAPIV2PublicationAndImportAreIndependent(t *testing.T) {
	engine := loginEngine(t)
	s := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	admin := signIntoPanel(t, engine, "admin", "admin")
	token, _ := sessionResponse(t, sessionCall(engine, "/api/addToken", url.Values{"expiry": {"0"}}, admin, ""), true).Obj.(string)
	if token == "" {
		t.Fatal("missing test token")
	}
	client := model.Client{Name: "example", Enable: true, Config: json.RawMessage("{}"), Links: json.RawMessage("[]"), Inbounds: json.RawMessage("[]")}
	if err := database.GetDB().Create(&client).Error; err != nil {
		t.Fatal(err)
	}

	const path = "/apiv2/shadowrocket/links?id=1"
	for _, bad := range []string{"", "invalid-token"} {
		sessionResponse(t, sessionCall(engine, path, nil, nil, bad), false)
	}
	checkShadowrocketAPIV2Formats(t, engine, token, false, false, true)
	if readShadowrocketAPIV2(t, engine, token, path).Problem != "disabled" {
		t.Fatal("unpublished links available")
	}

	patchShadowrocketAPIV2(t, &s.SettingService, map[string]string{"subURI": "https://sub.invalid/access/", "subShadowrocket": "true", "subShadowrocketConf": "[Rule]\nFINAL,PROXY\n", "subImportEnabled": "true"})
	checkShadowrocketAPIV2Formats(t, engine, token, true, true, true)
	info := readShadowrocketAPIV2(t, engine, token, path)
	signed, err := s.SettingService.ShadowrocketRuleID(&client)
	if err != nil || info.Problem != "" || info.Servers != "https://sub.invalid/access/example?format=shadowrocket" ||
		info.Rules != "https://sub.invalid/access/"+signed+"/shadowrocket.conf" ||
		info.Install != "https://sub.invalid/access/example/shadowrocket/install" {
		t.Fatal("incorrect signed links")
	}
	patchShadowrocketAPIV2(t, &s.SettingService, map[string]string{"subImportEnabled": "false"})
	checkShadowrocketAPIV2Formats(t, engine, token, true, false, false)
	if off := readShadowrocketAPIV2(t, engine, token, path); off.Install != "" || off.Servers != info.Servers || off.Rules != info.Rules {
		t.Fatal("quick import changed native subscriptions")
	}
	patchShadowrocketAPIV2(t, &s.SettingService, map[string]string{"subShadowrocketConf": ""})
	if empty := readShadowrocketAPIV2(t, engine, token, path); empty.Rules != "" || empty.Servers != info.Servers {
		t.Fatal("empty template changed native list")
	}
	checkShadowrocketAPIV2Denied(t, engine, token, &client, path)
	patchShadowrocketAPIV2(t, &s.SettingService, map[string]string{"subShadowrocket": "false", "subImportEnabled": "true"})
	checkShadowrocketAPIV2Formats(t, engine, token, false, false, true)
}

func checkShadowrocketAPIV2Denied(t *testing.T, engine http.Handler, token string, client *model.Client, path string) {
	t.Helper()
	if readShadowrocketAPIV2(t, engine, token, "/apiv2/shadowrocket/links?id=-1").Problem != "access" || readShadowrocketAPIV2(t, engine, token, "/apiv2/shadowrocket/links?id=99").Problem != "access" {
		t.Fatal("invalid client accepted")
	}
	if err := database.GetDB().Model(client).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	if denied := readShadowrocketAPIV2(t, engine, token, path); denied.Problem != "access" || denied.Servers != "" || denied.Rules != "" || denied.Install != "" {
		t.Fatal("disabled client received links")
	}
}

func patchShadowrocketAPIV2(t *testing.T, s *service.SettingService, values map[string]string) {
	t.Helper()
	raw, _ := json.Marshal(values)
	if err := s.Save(database.GetDB(), raw); err != nil {
		t.Fatal(err)
	}
}

func readShadowrocketAPIV2(t *testing.T, engine http.Handler, token, path string) sub.ShadowrocketInfo {
	t.Helper()
	response := sessionCall(engine, path, nil, nil, token)
	sessionResponse(t, response, true)
	var body struct {
		Obj sub.ShadowrocketInfo
	}
	if json.Unmarshal(response.Body.Bytes(), &body) != nil || !strings.Contains(response.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("expected private link response")
	}
	return body.Obj
}

func checkShadowrocketAPIV2Formats(t *testing.T, engine http.Handler, token string, shadowrocketDelivery, shadowrocketImport, legacyImport bool) {
	t.Helper()
	response := sessionCall(engine, "/apiv2/load", nil, nil, token)
	sessionResponse(t, response, true)
	var body struct {
		Obj struct {
			Delivery []string `json:"subDeliveryFormats"`
			Import   []string `json:"subImportFormats"`
		}
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"plain", "json", "clash", "happ"} {
		if !slices.Contains(body.Obj.Delivery, format) {
			t.Fatalf("missing legacy format: %s", format)
		}
	}
	for _, format := range []string{"clash", "happ"} {
		if slices.Contains(body.Obj.Import, format) != legacyImport {
			t.Fatalf("legacy import altered: %s", format)
		}
	}
	if slices.Contains(body.Obj.Delivery, "shadowrocket") != shadowrocketDelivery ||
		slices.Contains(body.Obj.Import, "shadowrocket") != shadowrocketImport {
		t.Fatal("incorrect Shadowrocket availability")
	}
}
