package sub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/warp"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"gopkg.in/yaml.v3"
)

func srSave(t *testing.T, patch map[string]string) {
	t.Helper()
	raw, _ := json.Marshal(patch)
	if err := (&service.SettingService{}).Save(database.GetDB(), raw); err != nil {
		t.Fatal(err)
	}
}
func srSeed(t *testing.T, name string) model.Client {
	t.Helper()
	links, _ := json.Marshal([]Link{
		{Type: "external", Uri: "vless://00000000-0000-4000-8000-000000000001@[2001:db8::1]:443?security=tls&sni=host.test&alpn=h2%2Chttp%2F1.1&type=ws&path=%2Fa%3Fq%3D%2B%23#same"},
		{Type: "external", Uri: "hysteria2://example@hy.invalid:443?obfs=gecko&obfs-password=placeholder&upmbps=8&mport=4100-4105&hop-interval=6#same"},
		{Type: "external", Uri: "unsupported://ignored.invalid:443"},
	})
	client := model.Client{Name: name, Enable: true, Remark: "Тест 🧪", Links: links, Config: json.RawMessage(`{}`), Inbounds: json.RawMessage(`[]`)}
	if err := database.GetDB().Create(&client).Error; err != nil {
		t.Fatal(err)
	}
	return client
}
func srRequest(engine http.Handler, method, raw string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, raw, nil)
	r.Host = "untrusted.invalid"
	r.Header.Set("X-Forwarded-Host", "untrusted.invalid")
	r.Header.Set("User-Agent", "Clash.Meta")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, r)
	return w
}
func srRead(t *testing.T, engine http.Handler, raw string) string {
	t.Helper()
	w := srRequest(engine, "GET", raw)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("expected private response", w.Code)
	}
	return w.Body.String()
}
func srAssertDenied(t *testing.T, engine http.Handler, info ShadowrocketInfo) {
	t.Helper()
	for _, raw := range []string{info.Servers, info.Rules, info.Install} {
		for _, method := range []string{"GET", "HEAD"} {
			w := srRequest(engine, method, raw)
			if w.Code != 400 || w.Header().Get("Profile-Title") != "" {
				t.Fatal("access survived", method)
			}
		}
	}
}

func TestShadowrocketHTTP(t *testing.T) {
	antiProbingDB(t)
	db := database.GetDB()
	client := srSeed(t, "demo +#🧪")
	other := srSeed(t, "other")
	engine, _ := antiProbingSubEngine(t)
	if ShadowrocketPreview(client.Id).Problem != "disabled" {
		t.Fatal("existing installations must opt in")
	}
	raw := "\ufeff[General]\r\nupdate-url = https://old.invalid/\r\n[Rule]\r\nFINAL,PROXY\r\n"
	srSave(t, map[string]string{"subURI": "https://sub.invalid/sub/", "subShadowrocket": "true", "subShadowrocketConf": raw})
	a, b := ShadowrocketPreview(client.Id), ShadowrocketPreview(other.Id)
	if a.Count != 2 || len(a.Issues) != 1 || a.Rules == b.Rules || strings.Contains(a.Rules, "demo") {
		t.Fatalf("invalid preview, problem=%s count=%d", a.Problem, a.Count)
	}
	s := srRead(t, engine, a.Servers)
	r := srRead(t, engine, a.Rules)
	srCheckPublishedContent(t, engine, a, b, raw, s, r)
	srSave(t, map[string]string{"subShadowrocketConf": "[Rule]\nFINAL,REJECT\n"})
	if srRead(t, engine, a.Servers) != s || srRead(t, engine, a.Rules) == r {
		t.Fatal("rule change not isolated")
	}
	if err := db.Model(&client).Update("links", json.RawMessage("[]")).Error; err != nil {
		t.Fatal(err)
	}
	if srRead(t, engine, a.Servers) != "proxies: []\n" || srRead(t, engine, a.Rules) != "[Rule]\nFINAL,REJECT\n" || srRead(t, engine, b.Servers) != s {
		t.Fatal("assignment change not isolated")
	}
	srSave(t, map[string]string{"subShadowrocketConf": ""})
	if srRequest(engine, "GET", a.Rules).Code != 400 || ShadowrocketPreview(client.Id).Rules != "" {
		t.Fatal("empty template published")
	}
	srSave(t, map[string]string{"subShadowrocketConf": raw})
	srCheckClientRevocation(t, engine, client, a, r)
	if err := db.Delete(&client).Error; err != nil {
		t.Fatal(err)
	}
	srAssertDenied(t, engine, a)
	srSave(t, map[string]string{"subShadowrocket": "false"})
	srAssertDenied(t, engine, b)
}

func TestShadowrocketReadIsolation(t *testing.T) {
	antiProbingDB(t)
	a, b := srSeed(t, "client-A"), srSeed(t, "client-B")
	srSave(t, map[string]string{"subShadowrocket": "true", "subURI": "https://subscription.invalid/sub/", "subShadowrocketConf": "[General]\nupdate-url = old\n"})
	engine, _ := antiProbingSubEngine(t)
	var wg sync.WaitGroup
	for _, client := range []model.Client{a, b} {
		address := ShadowrocketPreview(client.Id).Rules
		for range 12 {
			wg.Go(func() {
				r := srRequest(engine, "GET", address)
				if r.Code != 200 || !strings.Contains(r.Body.String(), address) {
					t.Error("wrong recipient")
				}
			})
		}
	}
	wg.Wait()
}

const (
	srInputKeepalive  = "persistent-keepalive"
	srOutputKeepalive = "keepalive"
)

func srCheckWireGuardKeepalive(t *testing.T, p map[string]any, want int) {
	t.Helper()
	if _, legacy := p[srInputKeepalive]; legacy || p[srOutputKeepalive] != want {
		t.Fatal("unexpected WireGuard keepalive field in Shadowrocket YAML")
	}
}

func TestShadowrocketKeepaliveOmitted(t *testing.T) {
	l := shadowrocketList{Proxies: []map[string]any{
		{"type": "wireguard", "amnezia-wg-option": map[string]any{"keepalive-timeout": "9-16"}},
		{"type": "test", srInputKeepalive: 17},
	}}
	body, err := l.yaml()
	srTestOK(t, err)
	var doc shadowrocketList
	srTestOK(t, yaml.Unmarshal(body, &doc))
	if _, exists := doc.Proxies[0][srOutputKeepalive]; exists {
		t.Fatal("an unset interval must remain absent")
	}
	options, _ := doc.Proxies[0]["amnezia-wg-option"].(map[string]any)
	if options["keepalive-timeout"] != "9-16" {
		t.Fatal("AWG timeout changed")
	}
	if doc.Proxies[1][srInputKeepalive] != 17 || doc.Proxies[1][srOutputKeepalive] != nil {
		t.Fatal("non-WireGuard record changed")
	}
}

func TestShadowrocketWireGuard(t *testing.T) {
	key, _ := wgtypes.GeneratePrivateKey()
	v := url.Values{"publickey": {key.PublicKey().String()}, "address": {"192.0.2.1/32,2001:db8::1/128"}, "mtu": {"1280"}, "udp": {"false"}, "reserved": {"0,1,255"}, "allowed-ips": {"0.0.0.0/0,::/0"}, srInputKeepalive: {"0"}, "pre-shared-key": {key.String()}, "dns": {"192.0.2.53"}}
	u := url.URL{Scheme: "wireguard", User: url.User(key.String()), Host: "[2001:db8::2]:2408", RawQuery: v.Encode(), Fragment: "WG"}
	l := &shadowrocketList{}
	l.externalURI(u.String(), "test")
	if len(l.Proxies) != 1 {
		t.Fatal(l.issues)
	}
	p := l.Proxies[0]
	if p["udp"] != false || p["ipv6"] != "2001:db8::1" || p["pre-shared-key"] != key.String() || p[srInputKeepalive] != uint64(0) {
		t.Fatal("WG fields lost")
	}
	body, err := l.yaml()
	srTestOK(t, err)
	var doc shadowrocketList
	srTestOK(t, yaml.Unmarshal(body, &doc))
	srCheckWireGuardKeepalive(t, doc.Proxies[0], 0)
	if p[srInputKeepalive] != uint64(0) || p[srOutputKeepalive] != nil {
		t.Fatal("serialization changed the in-memory WG profile")
	}
	for _, extra := range []string{"&jc=2", "&i1=placeholder", "&reserved=2", "&amnezia-wg-option=x"} {
		u.RawQuery = v.Encode() + extra
		l.externalURI(u.String(), "test")
	}
	if len(l.Proxies) != 1 {
		t.Fatal("silently simplified WG")
	}
}

func TestShadowrocketPublishedWarp(t *testing.T) {
	antiProbingDB(t)
	client := srSeed(t, "assigned")
	client.Links = json.RawMessage("[]")
	db := database.GetDB()
	o := warp.Defaults()
	o.RandomTrailers = true
	o.JC = 0
	o.Persistent = true
	o.Ranges["content-padding-addition"] = "0-0"
	o.I1 = "synthetic"
	options, _ := json.Marshal(o)
	profile := model.WarpProfile{Tag: "lab", Options: options}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.WarpAssignment{ClientID: client.Id, ProfileID: profile.ID}).Error; err != nil {
		t.Fatal(err)
	}
	key, _ := wgtypes.GeneratePrivateKey()
	credentials, _ := json.Marshal(warp.Credentials{DeviceID: "test", Token: "not-for-output", License: "lab", PrivateKey: key.String(), IPv4: "192.0.2.4", IPv6: "2001:db8::4", PeerKey: key.PublicKey().String(), Reserved: []int{0, 7, 255}, Host: "test.invalid", Port: 2408})
	for i, action := range []string{"", "revoke", "register"} {
		row := model.WarpRegistration{ClientID: client.Id, OwnerCreated: client.CreatedAt, ProfileID: profile.ID, Number: uint(i + 1), Data: credentials, Action: action}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	srCheckWarpPublication(t, client)
	var n int64
	if db.Model(&model.WarpRegistration{}).Count(&n).Error != nil || n != 3 {
		t.Fatal("read changed registrations")
	}
	if err := db.Where("client_id = ?", client.Id).Delete(&model.WarpAssignment{}).Error; err != nil {
		t.Fatal(err)
	}
	if l, err := shadowrocketServers(&client, true); err != nil || len(l.Proxies) != 0 {
		t.Fatal("revocation failed")
	}
}

func TestShadowrocketLocalTLS(t *testing.T) {
	antiProbingDB(t)
	client := srSeed(t, "local")
	client.Config = json.RawMessage(`{"vless":{"uuid":"00000000-0000-4000-8000-000000000002"}}`)
	client.Links = nil
	for i := 1; i <= 2; i++ {
		in := model.Inbound{Id: uint(i), Type: "vless", Tag: fmt.Sprintf("in-%d", i), Addrs: json.RawMessage("[]"), OutJson: json.RawMessage(`{"type":"vless","tag":"A","server":"host.invalid","server_port":443,"tls":{"enabled":true,"server_name":"sni.test","insecure":false,"utls":{"enabled":true,"fingerprint":"chrome"},"reality":{"enabled":true,"public_key":"synthetic","short_id":"0001"}}}`)}
		if err := database.GetDB().Create(&in).Error; err != nil {
			t.Fatal(err)
		}
	}
	client.Inbounds = json.RawMessage("[2,1,1]")
	l, err := shadowrocketServers(&client, true)
	if err != nil || len(l.Proxies) != 2 {
		t.Fatal(err)
	}
	for _, p := range l.Proxies {
		if p["skip-cert-verify"] != false || p["client-fingerprint"] != "chrome" || p["reality-opts"].(map[string]any)["short-id"] != "0001" {
			t.Fatal("missing TLS parameters")
		}
	}
	if err := database.GetDB().Model(&model.Inbound{}).Where("id = ?", 2).Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	l, err = shadowrocketServers(&client, true)
	if err != nil || len(l.Proxies) != 1 {
		t.Fatal("disabled route published")
	}
}

func srCheckPublishedContent(t *testing.T, engine http.Handler, a, b ShadowrocketInfo, raw, s, r string) {
	t.Helper()
	if r != strings.Replace(raw, "https://old.invalid/", a.Rules, 1) || strings.Contains(r, "untrusted") || strings.Contains(r, a.Servers) {
		t.Fatal("wrong self URL")
	}
	if strings.Contains(srRead(t, engine, b.Rules), a.Rules) {
		t.Fatal("foreign rules URL")
	}
	if !strings.HasPrefix(s, "proxies:") || !strings.Contains(s, "same-2") || strings.Contains(s, "rules:") || strings.Contains(s, "dns:") || !strings.Contains(s, "hop-interval: 6") {
		t.Fatal("expected proxies-only document")
	}
	var parsed map[string][]map[string]any
	if yaml.Unmarshal([]byte(s), &parsed) != nil || len(parsed) != 1 || len(parsed["proxies"]) != 2 {
		t.Fatal("invalid subscription")
	}
	if page := srRead(t, engine, a.Install); !strings.Contains(page, "shadowrocket://config/add/") || !strings.Contains(page, "data:image/png;base64,") || strings.Contains(page, "untrusted.invalid") {
		t.Fatal("bad installation page")
	}
	for _, raw := range []string{a.Servers, a.Rules, a.Install} {
		head := srRequest(engine, "HEAD", raw)
		if head.Code != 200 || head.Body.Len() != 0 {
			t.Fatal("HEAD")
		}
	}
	if srRequest(engine, "GET", strings.Replace(a.Rules, ".x", ".y", 1)+"x").Code == 200 {
		t.Fatal("invalid token")
	}
}

func srCheckClientRevocation(t *testing.T, engine http.Handler, client model.Client, a ShadowrocketInfo, r string) {
	t.Helper()
	db := database.GetDB()
	for _, patch := range []map[string]any{{"enable": false}, {"expiry": time.Now().Unix()}, {"volume": 4, "up": 1, "down": 3}, {"name": "changed"}} {
		if err := db.Model(&client).Updates(patch).Error; err != nil {
			t.Fatal(err)
		}
		srAssertDenied(t, engine, a)
		if err := db.Model(&client).Updates(map[string]any{"enable": true, "expiry": 0, "volume": 0, "up": 0, "down": 0, "name": "demo +#🧪"}).Error; err != nil {
			t.Fatal(err)
		}
		if srRead(t, engine, a.Rules) != r {
			t.Fatal("unexpected rules after renewal")
		}
	}
}

func srCheckWarpPublication(t *testing.T, client model.Client) {
	t.Helper()
	for range 2 {
		list, err := shadowrocketServers(&client, true)
		if err != nil || len(list.Proxies) != 1 {
			t.Fatal("wrong registration count", err)
		}
		text, err := list.yaml()
		if err != nil || bytes.Contains(text, []byte("not-for-output")) {
			t.Fatal("private metadata leaked")
		}
		var decoded shadowrocketList
		srTestOK(t, yaml.Unmarshal(text, &decoded))
		srCheckWireGuardKeepalive(t, decoded.Proxies[0], 25)
		for _, field := range []string{"amnezia-wg-option:", "version: 3", "jc: 0", "i1: synthetic", "0-0", "random-trailers: true", "disable-cookies: true", "remote-dns-resolve: true"} {
			if !bytes.Contains(text, []byte(field)) {
				t.Error("AWG projection missing", field)
			}
		}
	}
}
