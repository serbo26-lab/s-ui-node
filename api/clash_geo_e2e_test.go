package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/sub"
)

func TestClashGeoAuthenticated(t *testing.T) {
	engine := loginEngine(t)
	httpTest := newClashHTTPTest(t, engine)
	post := func(data []byte) (int, http.Header, []byte) { t.Helper(); return httpTest.post("clash-geo", data) }
	payload := []byte(`{"ip":"8.8.8.8","sourceIP":"192.168.1.1","domain":"chatgpt.com","sites":["category-ru","not-a-real-category"]}`)
	if code, _, _ := post(payload); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status %d", code)
	}
	httpTest.login()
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
