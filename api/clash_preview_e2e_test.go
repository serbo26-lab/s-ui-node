package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/sub"
	"gopkg.in/yaml.v3"
)

func TestClashPreviewAuthenticatedDraft(t *testing.T) {
	engine := loginEngine(t)
	db := database.GetDB()
	client := model.Client{Name: "preview-fixture", Enable: true, Config: json.RawMessage("{}"), Inbounds: json.RawMessage("[]"), Links: json.RawMessage(`[{"type":"external","uri":"vless://00000000-0000-4000-8000-000000000001@192.0.2.2:443?type=tcp&encryption=none#Fixture"}]`)}
	if err := db.Create(&client).Error; err != nil {
		t.Fatal(err)
	}
	var before []model.Setting
	if err := db.Order("key").Find(&before).Error; err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(engine)
	defer srv.Close()
	hc := srv.Client()
	hc.Jar, _ = cookiejar.New(nil)
	template := "mode: rule\nproxy-groups:\n  - name: Choice\n    type: select\n    proxies: [all]\nrules: ['MATCH,Choice']\n"
	payload := clashPreviewRequest{Client: client.Name, Template: template, NoDefaultGroups: true, SupportAll: true, DefaultUDP: true}
	post := func(p clashPreviewRequest) (int, http.Header, []byte) {
		t.Helper()
		data, _ := json.Marshal(p)
		req, _ := http.NewRequest("POST", srv.URL+"/api/clash-preview", bytes.NewReader(data))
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
	if code != 200 || headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected status/headers: %d %v", code, headers)
	}
	var response struct {
		Success bool
		Obj     struct{ Yaml string }
	}
	if err := json.Unmarshal(body, &response); err != nil || !response.Success {
		t.Fatalf("preview failed: %s (%v)", body, err)
	}
	var config struct {
		Proxies []map[string]interface{}
		Groups  []struct {
			Name    string
			Proxies []string
		} `yaml:"proxy-groups"`
	}
	if err := yaml.Unmarshal([]byte(response.Obj.Yaml), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Proxies) != 1 || config.Proxies[0]["udp"] != true || len(config.Groups) != 1 || len(config.Groups[0].Proxies) != 1 {
		t.Fatalf("bad preview: %s", response.Obj.Yaml)
	}
	if config.Groups[0].Proxies[0] != config.Proxies[0]["name"] {
		t.Fatal("generated membership mismatch")
	}
	expected, err := (&sub.ClashService{}).PreviewClash(client.Name, template, sub.ClashGenerationOptions{NoDefaultGroups: true, SupportAll: true, DefaultUDP: true})
	if err != nil {
		t.Fatal(err)
	}
	if expected != response.Obj.Yaml {
		t.Fatalf("API differs from generator: %v", err)
	}
	var after []model.Setting
	if err := db.Order("key").Find(&after).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("preview modified persisted settings")
	}
	payload.Template = "bad: ["
	_, _, invalid := post(payload)
	var errorResponse struct{ Success bool }
	if err := json.Unmarshal(invalid, &errorResponse); err != nil || errorResponse.Success {
		t.Fatalf("invalid template accepted: %s", invalid)
	}
	payload.Template = template
	payload.Client = "not-a-client"
	_, _, missing := post(payload)
	if err := json.Unmarshal(missing, &errorResponse); err != nil || errorResponse.Success {
		t.Fatalf("unknown client accepted: %s", missing)
	}
}
