package sub

import (
	"encoding/base64"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"gopkg.in/yaml.v3"
)

const srSampleTitle = "с т е с т + A & B"
const srSampleEncoded = "base64:0YEg0YIg0LUg0YEg0YIgKyBBICYgQg=="

func srCheckTitle(t *testing.T, headers http.Header, title string) {
	t.Helper()
	for _, name := range []string{"Profile-Title", "Subscription-Title"} {
		value := headers.Get(name)
		raw, ok := strings.CutPrefix(value, "base64:")
		decoded, err := base64.StdEncoding.Strict().DecodeString(raw)
		if len(headers.Values(name)) != 1 || !ok || err != nil || string(decoded) != title {
			t.Errorf("%s must encode the exact UTF-8 title once", name)
		}
		if title == srSampleTitle && value != srSampleEncoded {
			t.Error("wrong control string or padding")
		}
	}
}

func srCheckDisposition(t *testing.T, headers http.Header, full, fallback string) {
	t.Helper()
	value := headers.Get("Content-Disposition")
	mode, params, err := mime.ParseMediaType(value)
	if err != nil || mode != "inline" || params["filename"] != full || len(headers.Values("Content-Disposition")) != 1 {
		t.Errorf("invalid inline filename for %q", full)
	}
	first, extended, ok := strings.Cut(value, "; filename*=UTF-8''")
	unescaped, err := url.PathUnescape(extended)
	if !ok || err != nil || unescaped != full || strings.ContainsAny(extended, " \t\"") {
		t.Error("expected a single RFC 5987 filename")
	}
	_, plain, err := mime.ParseMediaType(first)
	name := plain["filename"]
	if err != nil || !strings.HasSuffix(name, ".yaml") || len(name) <= 5 || strings.ContainsAny(name, "/\\\"") || (fallback != "" && name != fallback) {
		t.Errorf("bad ASCII filename %q", name)
	}
	for _, r := range value {
		if r < 32 || r > 126 {
			t.Fatal("non-ASCII or control in disposition")
		}
	}
}

func srCheckListResponse(t *testing.T, engine http.Handler, address, title, full, fallback string) {
	t.Helper()
	var first http.Header
	for _, method := range []string{"GET", "HEAD"} {
		res := srRequest(engine, method, address)
		h := res.Header()
		if res.Code != 200 || h.Get("Content-Type") != "text/plain; charset=utf-8" || h.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("wrong %s status, type or cache policy", method)
		}
		srCheckTitle(t, h, title)
		srCheckDisposition(t, h, full, fallback)
		if method == "GET" {
			first = h
			srCheckBody(t, res.Body.Bytes())
			continue
		}
		if res.Body.Len() != 0 {
			t.Fatal("HEAD returned content")
		}
		for _, key := range []string{"Subscription-Userinfo", "Profile-Update-Interval", "Content-Disposition", "Profile-Title", "Subscription-Title"} {
			if len(h.Values(key)) != 1 || h.Get(key) != first.Get(key) {
				t.Errorf("%s differs on HEAD", key)
			}
		}
	}
}

func TestShadowrocketListTitles(t *testing.T) {
	client, engine := srAssignedClient(t)
	link := Link{Type: "external", Uri: srTestVLESS + "ws#independent"}
	srAssignLinks(t, client, link)
	other := srSeed(t, "second")
	srAssignLinks(t, other, link)
	address := ShadowrocketPreview(client.Id).Servers
	for _, tc := range []struct{ remark, title, full, ascii string }{
		{srSampleTitle, srSampleTitle, srSampleTitle + ".yaml", ""},
		{"Контроль", "Контроль", "Контроль.yaml", "subscription.yaml"},
		{"c т е с т + A & B", "c т е с т + A & B", "c т е с т + A & B.yaml", ""},
		{"A B", "A B", "A B.yaml", "A B.yaml"},
		{"A \"B\" +&#% 🧪", "A \"B\" +&#% 🧪", "A \"B\" +&#% 🧪.yaml", ""},
		{"🧪", "🧪", "🧪.yaml", "subscription.yaml"},
		{"X\r\n/Y\\Z\t\x00", "X/Y\\Z", "X_Y_Z.yaml", "X_Y_Z.yaml"},
		{"demo.yaml. ", "demo.yaml. ", "demo.yaml", "demo.yaml"},
		{".yaml", ".yaml", "subscription.yaml", "subscription.yaml"},
		{".../..", ".../..", "subscription.yaml", "subscription.yaml"},
		{"demo.YAML.yaml", "demo.YAML.yaml", "demo.yaml", "demo.yaml"},
		{"   ", "   ", "subscription.yaml", "subscription.yaml"},
		{"", "assigned", "assigned.yaml", "assigned.yaml"},
	} {
		srTestOK(t, database.GetDB().Model(&client).Update("remark", tc.remark).Error)
		srCheckListResponse(t, engine, address, tc.title, tc.full, tc.ascii)
	}
	srCheckListResponse(t, engine, ShadowrocketPreview(other.Id).Servers, other.Remark, other.Remark+".yaml", "subscription.yaml")
}

func TestShadowrocketTitleScope(t *testing.T) {
	client, engine := srAssignedClient(t)
	srAssignLinks(t, client, Link{Type: "external", Uri: srTestVLESS + "ws#independent"})
	info := ShadowrocketPreview(client.Id)
	base, _, _ := strings.Cut(info.Servers, "?")
	for _, method := range []string{"HEAD", "GET"} {
		list := srRequest(engine, method, info.Servers)
		standard := srRequest(engine, method, base)
		for _, key := range []string{"Subscription-Userinfo", "Profile-Update-Interval"} {
			if list.Header().Get(key) == "" || list.Header().Get(key) != standard.Header().Get(key) {
				t.Errorf("changed %s", key)
			}
		}
		for _, target := range []string{base, base + "?format=json", base + "?format=clash", base + "?format=happ", info.Install, info.Rules} {
			r := srRequest(engine, method, target)
			if r.Code != 200 || r.Header().Get("Subscription-Title") != "" || strings.HasPrefix(r.Header().Get("Content-Disposition"), "inline") || strings.HasPrefix(r.Header().Get("Profile-Title"), "base64:") {
				t.Errorf("Shadowrocket list title leaked to another route, status %d", r.Code)
			}
		}
	}
}

func srCheckBody(t *testing.T, body []byte) {
	t.Helper()
	var doc map[string][]map[string]any
	srTestOK(t, yaml.Unmarshal(body, &doc))
	if len(doc) != 1 || len(doc["proxies"]) != 1 || doc["proxies"][0]["name"] != "independent" {
		t.Fatal("list must preserve proxy name and only contain proxies")
	}
}

func TestShadowrocketInstallInstructions(t *testing.T) {
	client, engine := srAssignedClient(t)
	info := ShadowrocketPreview(client.Id)
	for lang, labels := range installLanguages {
		req := httptest.NewRequest("GET", info.Install, nil)
		req.Header.Set("Accept-Language", labels.Lang)
		res := httptest.NewRecorder()
		engine.ServeHTTP(res, req)
		page := res.Body.String()
		if labels.Verify == "" || !strings.Contains(page, labels.Verify) || strings.Count(page, `class="open"`) != 2 || strings.Contains(page, "sub://") {
			t.Errorf("missing activation check or changed two-step flow for %s", lang)
		}
	}
	srSave(t, map[string]string{"subShadowrocketConf": ""})
	page := srRead(t, engine, info.Install)
	if strings.Count(page, `class="open"`) != 1 || strings.Contains(page, installLanguages["en"].Verify) {
		t.Fatal("instructions shown for missing rules")
	}
}
