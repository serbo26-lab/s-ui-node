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

func TestPanelEditorAndAPIV2PreserveSeparateContracts(t *testing.T) {
	engine := loginEngine(t)
	s := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	admin := signIntoPanel(t, engine, "admin", "admin")
	tokenResponse := sessionCall(engine, "/api/addToken", url.Values{"expiry": {"0"}}, admin, "")
	token, _ := sessionResponse(t, tokenResponse, true).Obj.(string)
	if token == "" {
		t.Fatal("missing test token")
	}
	const savePath = "/api/save"
	form := url.Values{"object": {"clients"}, "action": {"new"}, "data": {`{"name":"example","enable":true,"inbounds":[],"config":{},"links":[]}`}}
	sessionResponse(t, sessionCall(engine, savePath, form, admin, ""), true)
	read := func(path string) service.EditorClient {
		t.Helper()
		response := sessionCall(engine, path, nil, admin, "")
		sessionResponse(t, response, true)
		var result struct {
			Obj struct {
				Clients []service.EditorClient `json:"clients"`
			} `json:"obj"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || len(result.Obj.Clients) != 1 {
			t.Fatalf("client read: %v", err)
		}
		return result.Obj.Clients[0]
	}
	list := read("/api/load")
	full := read("/api/clients?id=1")
	if list.EditRevision == "" || full.EditRevision != list.EditRevision || list.Config != nil || list.Links != nil || full.Config == nil {
		t.Fatal("different stamps or wrong projection")
	}
	legacy := sessionCall(engine, "/apiv2/clients?id=1", nil, nil, token)
	sessionResponse(t, legacy, true)
	if strings.Contains(legacy.Body.String(), "editRevision") {
		t.Fatal("browser stamp leaked to token contract")
	}
	form.Set("action", "editbulk")
	form.Set("data", `[{"id":1,"enable":false}]`)
	sessionResponse(t, sessionCall(engine, "/apiv2/save", form, nil, token), true)
	form.Set("action", "del")
	form.Set("data", "1")
	base := func(revision string) string { return `{"1":"` + revision + `"}` }
	for _, stamp := range []string{"", base(full.EditRevision)} {
		form.Set("clientBase", stamp)
		rejected := sessionCall(engine, savePath, form, admin, "")
		var result Msg
		if rejected.Code != http.StatusPreconditionFailed || json.Unmarshal(rejected.Body.Bytes(), &result) != nil || result.Success || result.Msg != "client_conflict" {
			t.Fatal("expected browser conflict")
		}
	}
	fresh := read("/api/clients")
	if fresh.Enable || fresh.EditRevision == full.EditRevision {
		t.Fatal("browser undid token change")
	}
	form.Set("clientBase", base(fresh.EditRevision))
	sessionResponse(t, sessionCall(engine, savePath, form, admin, ""), true)
}
