package sub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"gopkg.in/yaml.v3"
)

const srVMessJSON = `{"type":"vmess","server":"vm.invalid","server_port":"443","uuid":"00000000-0000-4000-8000-000000000022","alter_id":"16"`
const srSOCKSJSON = `{"type":"socks","server":"socks.invalid","server_port":1080`

func TestShadowrocketVMessSecurity(t *testing.T) {
	for _, tc := range []struct{ field, want string }{
		{"", "auto"}, {`,"security":""`, "auto"}, {`,"security":"auto"`, "auto"},
		{`,"security":"aes-128-gcm"`, "aes-128-gcm"}, {`,"security":"chacha20-poly1305"`, "chacha20-poly1305"}, {`,"security":"none"`, "none"},
		{`,"security":"zero"`, ""}, {`,"security":"unknown"`, ""}, {`,"security":false`, ""}, {`,"security":null`, ""},
	} {
		var list shadowrocketList
		list.remoteJSON(srDependencyFeed(false, srVMessJSON+tc.field+"}"), "feed")
		if tc.want == "" {
			if len(list.Proxies) != 0 || !list.conversionFailed || !slices.Equal(list.issues, []string{"feed:unsupported.security"}) {
				t.Errorf("%s: expected an explicit rejection, got %v", tc.field, list.issues)
			}
			continue
		}
		if len(list.Proxies) != 1 {
			t.Errorf("%s: rejected valid entry", tc.field)
			continue
		}
		p := list.Proxies[0]
		if p["cipher"] != tc.want || p["alterId"] != 16 {
			t.Errorf("%s: cipher=%v alterId=%v", tc.field, p["cipher"], p["alterId"])
		}
	}
}

func TestShadowrocketSOCKSVersion(t *testing.T) {
	for _, v := range []string{`"4a"`, `"4"`, "4", "false", "null", `"unknown"`, `"5"`, "5", `""`, ""} {
		var list shadowrocketList
		row := srSOCKSJSON
		if v != "" {
			row += `,"version":` + v
		}
		list.remoteJSON(srDependencyFeed(false, row+"}"), "feed")
		switch v {
		case "", `""`, `"5"`, "5":
			if len(list.Proxies) != 1 || list.Proxies[0]["type"] != "socks5" {
				t.Errorf("valid SOCKS5 version %s rejected", v)
			}
		default:
			if len(list.Proxies) != 0 || !list.conversionFailed || !slices.Equal(list.issues, []string{"feed:unsupported.version"}) {
				t.Errorf("SOCKS %s: got %d entries and %v", v, len(list.Proxies), list.issues)
			}
		}
	}
}

func TestShadowrocketLocalHopBeforeOverrides(t *testing.T) {
	c, handler := srAssignedClient(t)
	db := database.GetDB()
	in := model.Inbound{Id: 1, Type: "vless", Enable: true, Tag: "demo", Addrs: json.RawMessage("[]")}
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	url := ShadowrocketPreview(c.Id).Servers
	for _, tc := range []struct{ field, issue string }{
		{`"chain":"hop"`, "unsupported.chain"}, {`"UnDerLying_Proxy":"hop"`, "unsupported.underlying-proxy"},
		{`"PROXY_PASS":false`, "unsupported.proxy-pass"}, {`"DIALER_PROXY":"hop"`, "unsupported.dialer-proxy"},
		{`"Detour":"hop"`, "unsupported.detour"}, {`"chain":"hop","CHAIN":""`, "invalid"},
		{`"chain":null`, "unsupported.chain"}, {`"chain":" "`, "unsupported.chain"},
		{`"chain":""`, ""}, {`"metadata":{"chain":"note"}`, ""},
	} {
		in.OutJson = json.RawMessage(srDependencyRecord(false, "local", tc.field))
		srTestOK(t, db.Save(&in).Error)
		info := ShadowrocketPreview(c.Id)
		if tc.issue == "" {
			srExpectList(t, handler, url, 200, "local.invalid")
			continue
		}
		if !slices.Equal(info.Issues, []string{"local.1:" + tc.issue}) {
			t.Errorf("%s: issues %v", tc.field, info.Issues)
		}
		srExpectList(t, handler, url, 400)
		srAssignLinks(t, c, Link{Type: "external", Uri: srTestHY2})
		srExpectList(t, handler, url, 200, "hy.invalid")
		srAssignLinks(t, c)
	}
	// A per-client field must neither erase a required hop nor introduce one silently.
	for _, pair := range [][2]string{{"hop", ""}, {"", "hop"}} {
		in.OutJson = json.RawMessage(srDependencyRecord(false, "local", fmt.Sprintf(`"chain":%q`, pair[0])))
		srTestOK(t, db.Save(&in).Error)
		cfg := json.RawMessage(fmt.Sprintf(`{"vless":{"chain":%q}}`, pair[1]))
		srTestOK(t, db.Model(&c).Update("config", cfg).Error)
		srExpectList(t, handler, url, 400)
	}
}

func TestShadowrocketProviderProtocolRefresh(t *testing.T) {
	c, handler := srAssignedClient(t)
	var body atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body.Load().(string)) }))
	defer server.Close()
	srAssignLinks(t, c, Link{Type: "sub", Uri: server.URL})
	info := ShadowrocketPreview(c.Id)
	rules := srRead(t, handler, info.Rules)
	vm := srVMessJSON + `,"security":"aes-128-gcm"}`
	for _, bad := range []string{
		srSOCKSJSON + `,"version":"4a"}`,
		srSOCKSJSON + `,"version":5.0000000000000001}`,
		srVMessJSON + `,"scy":"none"}`,
		srVMessJSON + `,"cipher":"none"}`,
	} {
		body.Store(srDependencyFeed(false, bad))
		srExpectList(t, handler, info.Servers, 400)
		body.Store(srDependencyFeed(false, vm, bad, srSOCKSJSON+"}"))
		srExpectList(t, handler, info.Servers, 200, "vm.invalid", "socks.invalid")
	}
	var list shadowrocketList
	srTestOK(t, yaml.Unmarshal([]byte(srRead(t, handler, info.Servers)), &list))
	if len(list.Proxies) != 2 || list.Proxies[0]["cipher"] != "aes-128-gcm" || list.Proxies[1]["type"] != "socks5" {
		t.Error("wrong protocol or cipher on the wire")
	}
	if srRead(t, handler, info.Rules) != rules {
		t.Error("changed rules during refresh")
	}
}

func TestShadowrocketProtocolAliases(t *testing.T) {
	for _, row := range []string{
		srSOCKSJSON + `,"version":"4a","Version":"5"}`,
		srVMessJSON + `,"security":"none","security":"auto"}`,
		srVMessJSON + `,"Security":"unsupported"}`,
	} {
		var list shadowrocketList
		list.remoteJSON(srDependencyFeed(false, row), "feed")
		if len(list.Proxies) != 0 || !list.conversionFailed {
			t.Error("ambiguous or unsupported protocol override accepted")
		}
	}
	for _, member := range []string{`"scy":"none"`, `"scy":true`, `"security":"none"`} {
		var list shadowrocketList
		list.externalURI(srDependencyRecord(true, "demo", member), "link")
		if len(list.Proxies) != 0 || !list.conversionFailed {
			t.Error("VMess link security was silently replaced")
		}
	}
}

func TestShadowrocketSavePublicIP(t *testing.T) {
	antiProbingDB(t)
	for _, ip := range []string{"192.0.2.1", "[2001:db8::1]", "2001:0DB8::2", ""} {
		srSave(t, map[string]string{"subShadowrocketIP": ip})
	}
	for _, ip := range []string{"host.invalid", "10.0.0.7", "127.1", "100.65.0.1", "[::1]", "fd00::7", "[192.0.2.1]"} {
		patch, err := json.Marshal(map[string]string{"subShadowrocketIP": ip})
		srTestOK(t, err)
		if err := (&service.SettingService{}).Save(database.GetDB(), patch); !errors.Is(err, service.ErrShadowrocketAddress) {
			t.Errorf("Save(%q) did not reject invalid IP: %v", ip, err)
		}
	}
}
