package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
)

func TestWarpRetryPlanContract(t *testing.T) {
	engine := loginEngine(t)
	admin := signIntoPanel(t, engine, "admin", "admin")
	tokenResponse := sessionCall(engine, "/api/addToken", url.Values{"expiry": {"0"}}, admin, "")
	token := sessionResponse(t, tokenResponse, true).Obj.(string)
	db := database.GetDB()
	data, err := json.Marshal(warp.Credentials{PrivateKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.Client{Id: 11, CreatedAt: 20, Name: "test"},
		&model.WarpAssignment{ClientID: 11, ProfileID: 7},
		&model.WarpRegistration{ClientID: 11, ProfileID: 7, Number: 1, OwnerCreated: 20, Data: data, Error: "registration"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	post := func(body string, legacyToken, success bool) Msg {
		t.Helper()
		path := "/api/warp/register"
		if legacyToken {
			path = "/apiv2/warp/register"
		}
		req := httptest.NewRequest(http.MethodPost, panelTestURL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", panelTestURL)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		if legacyToken {
			req.Header.Set("Token", token)
		} else {
			req.AddCookie(admin)
		}
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		return sessionResponse(t, response, success)
	}
	const start = `{"client":11,"profile":7,"manual":false`
	const retry = start + `,"retryPlan":`
	for _, invalid := range []string{
		"null", "[]", "{}", `[{"number":"1","uncertain":true}]`, `[{"number":1}]`,
		`[{"number":1,"uncertain":null}]`, `[{"number":1,"uncertain":true,"revision":123}]`, `[{"number":1,"uncertain":true,"other":2}]`,
	} {
		if rejected := post(retry+invalid+"}", false, false); rejected.Msg != "warp_invalid" {
			t.Fatal("malformed retry plan was treated as a valid command")
		}
	}
	const exact = `[{"number":1,"uncertain":true}]}`
	post(`{"client":11,"profile":7,"manual":true,"retryPlan":`+exact, false, false)
	stale := post(retry+`[{"number":1,"uncertain":false}]}`, false, false)
	if stale.Msg != "warp_retry_changed" || stale.Obj != nil {
		t.Fatal("expected a safe retry conflict")
	}
	post(retry+exact, false, true)
	post(retry+exact, false, false)
	// An older registration without a revision is still actionable once.
	// Saving another failed attempt must invalidate that original plan.
	if err := db.Model(&model.WarpAssignment{}).Where("client_id = ?", 11).Updates(map[string]any{"cursor": 0, "retry": false}).Error; err != nil {
		t.Fatal(err)
	}
	err = db.Model(&model.WarpRegistration{}).Where("client_id = ?", 11).
		Update("data", []byte(`{"private_key":"fixture","retry_revision":"current"}`)).Error
	if err != nil {
		t.Fatal(err)
	}
	for _, plan := range []string{exact, `[{"number":1,"uncertain":true,"revision":"old"}]}`} {
		if post(retry+plan, false, false).Msg != "warp_retry_changed" {
			t.Fatal("omitted or stale revision permitted a retry")
		}
	}
	post(retry+`[{"number":1,"uncertain":true,"revision":"current"}]}`, false, true)
	// Existing token integrations can continue to omit retryPlan.
	if err := db.Model(&model.WarpAssignment{}).Where("client_id = ?", 11).Updates(map[string]any{"cursor": 0, "retry": false}).Error; err != nil {
		t.Fatal(err)
	}
	post(start+"}", true, true)
}
