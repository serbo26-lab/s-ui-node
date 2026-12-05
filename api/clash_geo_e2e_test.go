package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/sub"
)

func TestClashGeoAuthenticated(t *testing.T) {
	engine := loginEngine(t)
	srv := httptest.NewServer(engine)
	defer srv.Close()
	hc := srv.Client()
	hc.Jar, _ = cookiejar.New(nil)
	post := func(data []byte) (int, http.Header, []byte) {
		t.Helper()
		req, _ := http.NewRequest("POST", srv.URL+"/api/clash-geo", bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", srv.URL)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		res, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var buf bytes.Buffer
		buf.ReadFrom(res.Body)
		return res.StatusCode, res.Header, buf.Bytes()
	}
	payload := []byte(`{"ip":"8.8.8.8","sourceIP":"192.168.1.1","domain":"chatgpt.com","sites":["category-ru","not-a-real-category"]}`)
	if code, _, _ := post(payload); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status %d", code)
	}
	form := url.Values{"user": {"admin"}, "pass": {"admin"}}
	req, _ := http.NewRequest("POST", srv.URL+"/api/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", srv.URL)
	login, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	code, headers, body := post(payload)
	if code != http.StatusOK || headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected status/headers: %d %v", code, headers)
	}
	var response struct {
		Success bool
		Obj     sub.ClashGeoResult
	}
	if err := json.Unmarshal(body, &response); err != nil || !response.Success {
		t.Fatalf("geo lookup failed: %s (%v)", body, err)
	}
	if os.Getenv("SUI_CLASH_GEODATA_DIR") != "" {
		if !response.Obj.IPAvailable || !response.Obj.SiteAvailable || response.Obj.IPCodes == nil || response.Obj.SourceIPCodes == nil {
			t.Fatal("configured geodata not available")
		}
		if _, ok := response.Obj.Sites["category-ru"]; !ok {
			t.Fatal("known category missing")
		}
		if _, ok := response.Obj.Sites["not-a-real-category"]; ok {
			t.Fatal("unknown category returned as known")
		}
	}
	t.Logf("GEO-RESPONSE %s", body)
	_, _, invalid := post([]byte(`{"domain":"` + strings.Repeat("x", 254) + `"}`))
	var bad struct{ Success bool }
	if err := json.Unmarshal(invalid, &bad); err != nil || bad.Success {
		t.Fatalf("invalid request accepted: %s", invalid)
	}
}
