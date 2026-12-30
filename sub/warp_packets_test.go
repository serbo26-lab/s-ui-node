package sub

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"gopkg.in/yaml.v3"
)

func TestClashInitialPacketsHTTP(t *testing.T) {
	antiProbingDB(t)
	seedWarpGroupHTTP(t, []warpHTTPCase{{"packets", "normal", true, true}}, model.NodeInbound{
		Id: 2, NodeId: 1, Tag: "vless", Type: "vless", Enable: true, ConnectionKey: "fixture-vless",
		Options: []byte(`{"listen":"::","listen_port":8443}`),
	})
	db := database.GetDB()
	o := warp.Defaults()
	o.I1Mode, o.I1 = "manual", "<b 0x00ff><r 8>"
	requireWarpGroupOK(t, warp.SaveProfile(db, warp.Profile{ID: 1, Tag: "Russia", Options: o}))
	engine, prefix := antiProbingSubEngine(t)
	for _, tc := range []struct {
		name, template string
		shared         bool
	}{
		{"plain", checksTemplate, false},
		{"shared", checksTemplate, true},
		{"fallback", strings.Replace(checksTemplate, "expected-status: 204", "expected-status: 200", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireWarpGroupOK(t, db.Model(&model.Setting{}).Where("key = ?", "subClashExt").Update("value", tc.template).Error)
			setSharedChecks(t, tc.name != "plain")
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, prefix+"packets?format=clash", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("status %d", w.Code)
			}
			var doc map[string]any
			requireWarpGroupOK(t, yaml.Unmarshal(w.Body.Bytes(), &doc))
			assertPacketRoutes(t, doc, o, tc.shared)
			t.Run("Mihomo", func(t *testing.T) { checkConsumer(t, "MIHOMO_BIN", w.Body.String(), "-t", "-f") })
		})
	}
}

func assertPacketRoutes(t *testing.T, doc map[string]any, o warp.Options, shared bool) {
	t.Helper()
	proxies, hop := packetRouteTargets(t, doc, shared)
	var chains []string
	found := false
	for _, p := range proxies {
		if p["type"] == "wireguard" {
			awg := p["amnezia-wg-option"].(map[string]any)
			found = p["name"] == "Russia #1" && awg["i1"] == o.I1 && awg["i2"] == *o.I2 && awg["i3"] == *o.I3 && awg["i4"] == *o.I4 && awg["i5"] == *o.I5
			continue
		}
		if p["amnezia-wg-option"] != nil {
			t.Fatal("packet options leaked to another protocol")
		}
		if p[dialerKey] == hop {
			chains = append(chains, p["type"].(string))
		}
	}
	slices.Sort(chains)
	if !found || !slices.Equal(chains, []string{"hysteria2", "vless"}) || !slices.Equal(proxyNames(doc["rules"]), []string{"MATCH,Main"}) {
		t.Fatalf("packet or routing mismatch: tunnel=%v, chains=%v", found, chains)
	}
}

func packetRouteTargets(t *testing.T, doc map[string]any, shared bool) ([]map[string]any, string) {
	t.Helper()
	proxies := proxyGroupList(doc["proxies"])
	groups := proxyGroupList(doc[groupsKey])
	hop := "Russia #1"
	if shared {
		provider := doc["proxy-providers"].(map[string]any)[sharedProvider].(map[string]any)
		proxies = proxyGroupList(provider["payload"])
		if len(groups) != 4 || groups[3]["hidden"] != true || groups[3]["filter"] != `\ARussia #1\z` {
			t.Fatal("broken selector")
		}
		hop = groups[3]["name"].(string)
	} else if len(groups) != 3 || doc["proxy-providers"] != nil {
		t.Fatal("unexpected groups or provider")
	}
	return proxies, hop
}

func TestShadowrocketIgnoresClashInitialPackets(t *testing.T) {
	client, engine := srAssignedClient(t)
	srAssignedProfile(t, client, 1)
	o := warp.Defaults()
	o.InitialPackets = warp.InitialPackets{I2: new(""), I3: new(""), I4: new(""), I5: new("")}
	save := func(regenerate bool) {
		t.Helper()
		srTestOK(t, warp.SaveProfile(database.GetDB(), warp.Profile{ID: 1, Tag: "Hop", Options: o, RegenerateI1: regenerate}))
	}
	save(false)
	path := ShadowrocketPreview(client.Id).Servers
	before := srRead(t, engine, path)
	o.I2, o.I5 = new("<r 8>"), new("<b 0x00aA>")
	o.I1Mode, o.I1Query, o.Domain = "dns", "AAAA", "lab.example"
	save(false)
	if after := srRead(t, engine, path); before != after || before == "" {
		t.Fatal("Clash packets changed Shadowrocket output")
	}
	o.I1Mode, o.Domain = "quic", "custom.example.test"
	save(false)
	custom := srRead(t, engine, path)
	if custom == before || custom == "" {
		t.Fatal("expected custom QUIC in the Shadowrocket subscription")
	}
	o.I1Mode, o.Domain = "dns", "query.example.test"
	save(true)
	if after := srRead(t, engine, path); after != custom {
		t.Fatal("a stale renewal flag changed the Shadowrocket subscription")
	}
}
