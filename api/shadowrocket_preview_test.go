package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/sub"
)

const emptySRPolicy = `{"version":1,"enabled":true,"allow":[]}`

type srEditorAPI struct {
	base, settings string
	cookie         *http.Cookie
	token          string
}

func srEditorAPIs(t *testing.T) (http.Handler, []srEditorAPI) {
	t.Helper()
	h := loginEngine(t)
	s := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	admin := signIntoPanel(t, h, "admin", "admin")
	token := sessionResponse(t, sessionCall(h, "/api/addToken", url.Values{"expiry": {"0"}}, admin, ""), true).Obj.(string)
	return h, []srEditorAPI{
		{"/api", settingsPath + "?editor=1", admin, ""},
		{"/apiv2", tokenSettingsPath + "?settingsBase=1", nil, token},
	}
}

func (a srEditorAPI) preview(t *testing.T, h http.Handler, form url.Values) sub.ShadowrocketFilterInfo {
	t.Helper()
	res := sessionCall(h, a.base+"/shadowrocketPreview", form, a.cookie, a.token)
	sessionResponse(t, res, true)
	var body struct{ Obj sub.ShadowrocketFilterInfo }
	if json.Unmarshal(res.Body.Bytes(), &body) != nil || res.Header().Get("Cache-Control") != "private, no-store" || strings.Contains(res.Body.String(), "secret-fixture") {
		t.Fatal("expected a private, sanitized filter preview")
	}
	return body.Obj
}

func TestShadowrocketPreviewAuthorizationAndForm(t *testing.T) {
	h, apis := srEditorAPIs(t)
	form := url.Values{"id": {"1"}}
	if sessionCall(h, "/api/shadowrocketPreview", form, nil, "").Code != http.StatusUnauthorized {
		t.Fatal("preview not protected by a browser session")
	}
	for _, bad := range []string{"", "invalid"} {
		sessionResponse(t, sessionCall(h, "/apiv2/shadowrocketPreview", form, nil, bad), false)
	}
	for _, a := range apis {
		if a.preview(t, h, form).Problem != "access" {
			t.Fatal("missing client accepted")
		}
		for i, invalid := range []url.Values{
			{}, {"id": {"0"}}, {"id": {"1", "2"}},
			{"id": {"1"}, "template": {"draft"}}, {"id": {"1"}, "checkTemplate": {"draft"}},
			{"id": {"1"}, "policy": {" "}}, {"id": {"1"}, "policy": {emptySRPolicy, emptySRPolicy}},
			{"id": {"1"}, "inspect": {""}}, {"id": {"1"}, "inspect": {"https://example.invalid/secret-fixture"}},
			{"id": {"1"}, "inspect": {"sub." + strings.Repeat("F", 64)}},
			{"id": {"1"}, "inspect": {"sub." + strings.Repeat("a", 64), "sub." + strings.Repeat("b", 64)}},
			{"id": {"1"}, "uri": {"https://example.invalid/secret-fixture"}},
		} {
			if a.preview(t, h, invalid).Problem != "filter" {
				t.Fatalf("%s accepted invalid form %d", a.base, i)
			}
		}
	}
}

func TestShadowrocketFilterCheckWithoutClient(t *testing.T) {
	h, apis := srEditorAPIs(t)
	for _, a := range apis {
		for template, want := range map[string]float64{
			"":                    0,
			"[Rule]\nFINAL,PROXY": 0,
			"[Proxy Group]\nDemo=url-test,DIRECT,PROXY": 2,
			"[Proxy Group]\nPROXY=select,DIRECT":        2,
		} {
			form := url.Values{"checkTemplate": {template}}
			res := sessionCall(h, a.base+"/shadowrocketPreview", form, a.cookie, a.token)
			data := sessionResponse(t, res, true).Obj.(map[string]any)
			if data["line"] != want || len(data) != 1 {
				t.Fatal("template check must return only the line number")
			}
		}
	}
}

func TestShadowrocketPreviewInspectsAssignedSourceOnly(t *testing.T) {
	h, apis := srEditorAPIs(t)
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte("hysteria2://secret-fixture@provider.invalid:443"))
	}))
	t.Cleanup(provider.Close)
	links, _ := json.Marshal([]sub.Link{
		{Type: "external", Uri: "hysteria2://secret-fixture@one.invalid:443"},
		{Type: "sub", Uri: provider.URL + "/secret-fixture"},
	})
	client := model.Client{Id: 1, Name: "test", Enable: true, Config: json.RawMessage("{}"), Inbounds: json.RawMessage("[]"), Links: links}
	if err := database.GetDB().Create(&client).Error; err != nil {
		t.Fatal(err)
	}
	for _, a := range apis {
		before := calls.Load()
		form := url.Values{"id": {"1"}}
		info := a.preview(t, h, form)
		if info.Problem != "" || info.Count != 1 || info.Deferred != 1 || len(info.Candidates) != 1 || len(info.Sources) != 1 || !shadowrocketInspectID.MatchString(info.Sources[0].Source) {
			t.Fatalf("%s missing local candidate or deferred source (%s)", a.base, info.Problem)
		}
		a.checkDraft(t, h, form)
		if calls.Load() != before {
			t.Fatal("draft inspection contacted the external provider")
		}
		form.Del("policy")
		form.Set("inspect", "sub."+strings.Repeat("0", 64))
		if a.preview(t, h, form).Problem != "filter" || calls.Load() != before {
			t.Fatal("unexpected external read")
		}
		form.Set("inspect", info.Sources[0].Source)
		checked := a.preview(t, h, form)
		if checked.Problem != "" || len(checked.Candidates) != 2 || calls.Load() != before+1 {
			t.Fatal("expected exactly one explicit inspection")
		}
	}
}

func (a srEditorAPI) checkDraft(t *testing.T, h http.Handler, form url.Values) {
	t.Helper()
	form.Set("policy", "{")
	if a.preview(t, h, form).Problem != "filter" {
		t.Fatal("partial policy was silently ignored")
	}
	form.Set("policy", emptySRPolicy)
	if draft := a.preview(t, h, form); draft.Count != 0 || draft.Excluded < 1 || len(draft.Candidates) != 1 || draft.Candidates[0].Allowed || draft.Candidates[0].Reason == "" {
		t.Fatal("draft allowlist not applied")
	}
	form.Set("template", "[Rule]\nFINAL,Missing")
	form.Set("chains", "[]")
	form.Set("warpOnly", "[]")
	if draft := a.preview(t, h, form); !slices.Contains(draft.Issues, "rules:filter.target") {
		t.Fatal("preview must validate the draft template locally")
	}
	form.Set("template", "")
	if draft := a.preview(t, h, form); draft.Problem != "" || slices.Contains(draft.Issues, "rules:filter.target") {
		t.Fatal("an explicitly cleared template must be accepted")
	}
}

func TestShadowrocketFilterHTTPVersions(t *testing.T) {
	h, apis := srEditorAPIs(t)
	const key = service.ShadowrocketFilterSetting
	const disabled = `{"version":1,"enabled":false,"allow":[]}`
	read := func(a srEditorAPI, want string) string {
		t.Helper()
		obj := sessionResponse(t, sessionCall(h, a.settings, nil, a.cookie, a.token), true).Obj.(map[string]any)
		v, _ := obj["settingsBase"].(map[string]any)[key].(string)
		if obj["settings"].(map[string]any)[key] != want || v == "" {
			t.Fatalf("%s missing saved filter or version", a.base)
		}
		b, _ := json.Marshal(map[string]any{key: v})
		return string(b)
	}
	// A rules edit between reading the draft and committing it must also
	// invalidate the opaque version, even though the allowlist did not change.
	staleVersion := read(apis[0], disabled)
	patchShadowrocketAPIV2(t, &service.SettingService{}, map[string]string{"subShadowrocketConf": "[Rule]\nFINAL,PROXY\n"})
	activate, _ := json.Marshal(map[string]string{key: emptySRPolicy})
	staleForm := url.Values{"object": {"settings"}, "action": {"set"}, "settingsBase": {staleVersion}, "data": {string(activate)}}
	for _, b := range apis {
		if sessionCall(h, b.base+"/save", staleForm, b.cookie, b.token).Code != http.StatusPreconditionFailed {
			t.Fatalf("%s ignored changed rules", b.base)
		}
	}

	old := disabled
	for _, edit := range []struct {
		api   srEditorAPI
		value string
	}{
		{apis[0], emptySRPolicy}, {apis[1], disabled}, {apis[1], emptySRPolicy},
	} {
		a, want := edit.api, edit.value
		base := read(a, old)
		patch, _ := json.Marshal(map[string]string{key: want})
		form := url.Values{"object": {"settings"}, "action": {"set"}, "data": {string(patch)}}
		if sessionCall(h, a.base+"/save", form, a.cookie, a.token).Code != http.StatusPreconditionFailed {
			t.Fatal("unstamped change accepted")
		}
		form.Set("settingsBase", base)
		sessionResponse(t, sessionCall(h, a.base+"/save", form, a.cookie, a.token), true)
		stale, _ := json.Marshal(map[string]string{key: old})
		form.Set("data", string(stale))
		for _, b := range apis {
			if sessionCall(h, b.base+"/save", form, b.cookie, b.token).Code != http.StatusPreconditionFailed {
				t.Fatalf("%s accepted stale change", b.base)
			}
			read(b, want)
		}
		old = want
	}
}
