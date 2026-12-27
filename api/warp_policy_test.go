package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWarpRegistrationPolicy(t *testing.T) {
	engine := loginEngine(t)
	admin := signIntoPanel(t, engine, "admin", "admin")
	const path = "/api/warp/policy"
	check := func(byIP bool, count float64) {
		t.Helper()
		obj := sessionResponse(t, sessionCall(engine, path, nil, admin, ""), true).Obj.(map[string]any)
		if obj["by_ip"] != byIP || obj["fixed_count"] != count {
			t.Fatal("unexpected WARP policy", obj)
		}
	}
	post := func(body string, success bool) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, panelTestURL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", panelTestURL)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.AddCookie(admin)
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		sessionResponse(t, response, success)
	}
	check(false, 1)
	post(`{"by_ip":false,"fixed_count":2}`, true)
	check(false, 2)
	for _, invalid := range []string{"null", "0", "-1", "1.5", `"2"`, "101", "true"} {
		post(`{"by_ip":false,"fixed_count":`+invalid+"}", false)
	}
	post(`{"fixed_count":3}`, false)
	check(false, 2)
	post(`{"by_ip":true}`, true)
	check(true, 2)
	post(`{"by_ip":false}`, true)
	check(false, 1)
	post(`{"by_ip":false,"fixed_count":100}`, true)
	check(false, 100)
}
