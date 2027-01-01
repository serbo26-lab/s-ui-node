package sub

import (
	"maps"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/warp"
	"gopkg.in/yaml.v3"
)

func TestWarpRecoveryCheckURL(t *testing.T) {
	u, err := url.Parse(warp.RecoveryCheckURL())
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Path != "/cdn-cgi/trace" {
		t.Fatal("invalid WARP check URL")
	}
	addr, err := netip.ParseAddr(u.Hostname())
	if err != nil || !addr.IsGlobalUnicast() || addr.IsPrivate() {
		t.Fatal("recovery checks require a public address independent of client DNS")
	}
}

func TestClashWarpRecovery(t *testing.T) {
	antiProbingDB(t)
	seedWarpGroupHTTP(t, []warpHTTPCase{
		{"normal", "normal", true, true}, {"limited", "restricted", true, false}, {"missing", "normal", false, true},
	}, model.NodeInbound{Id: 2, NodeId: 1, Tag: "vless", Type: "vless", Enable: true, ConnectionKey: "fixture-vless",
		Options: []byte(`{"listen":"::","listen_port":8443}`)})
	db := database.GetDB()
	requireWarpGroupOK(t, db.Model(&model.Setting{}).Where("key = ?", "subClashExt").Update("value", checksTemplate).Error)
	toggle := func(value bool) {
		t.Helper()
		o := warp.Defaults()
		o.ClashRecovery = &value
		requireWarpGroupOK(t, warp.SaveProfile(db, warp.Profile{ID: 1, Tag: "Hop", Options: o}))
	}
	render := func(client string) string {
		t.Helper()
		raw, _, err := (&ClashService{}).GetClash(client)
		requireWarpGroupOK(t, err)
		return *raw
	}
	toggle(false)
	before := render("normal")
	missing := render("missing")
	toggle(true)
	if missing != render("missing") {
		t.Fatal("a client without a registration received a changed profile")
	}
	for _, client := range []string{"normal", "limited"} {
		t.Run(client, func(t *testing.T) {
			raw := render(client)
			var doc map[string]any
			requireWarpGroupOK(t, yaml.Unmarshal([]byte(raw), &doc))
			assertWarpRecovery(t, doc, client == "limited")
			t.Run("Mihomo", func(t *testing.T) { checkConsumer(t, "MIHOMO_BIN", raw, "-t", "-f") })
		})
	}
	pair := render("normal")
	setSharedChecks(t, true)
	for i, client := range []string{"normal", "limited"} {
		t.Run(client+"Shared", func(t *testing.T) {
			raw := render(client)
			var doc map[string]any
			requireWarpGroupOK(t, yaml.Unmarshal([]byte(raw), &doc))
			assertRecoverySharing(t, doc, PreviewClashChecks(uint(i+1)), client == "limited")
			t.Run("Mihomo", func(t *testing.T) { checkConsumer(t, "MIHOMO_BIN", raw, "-t", "-f") })
		})
	}
	if report := PreviewClashChecks(3); report.Recovery || report.Status != "shared" {
		t.Fatal("client without a WARP registration lost ordinary sharing")
	}
	t.Run("ExcludeType", func(t *testing.T) {
		template := strings.ReplaceAll(checksTemplate, "include-all-proxies: true, url:", "include-all-proxies: true, exclude-type: 'Http|WireGuard', url:")
		template = strings.Replace(template, "proxies: [Fast, Reserve]", "proxies: [Fast, Reserve], exclude-type: Fallback", 1)
		requireWarpGroupOK(t, db.Model(&model.Setting{}).Where("key = ?", "subClashExt").Update("value", template).Error)
		for i, client := range []string{"normal", "limited"} {
			raw := render(client)
			var doc map[string]any
			requireWarpGroupOK(t, yaml.Unmarshal([]byte(raw), &doc))
			assertFilteredRecovery(t, doc, PreviewClashChecks(uint(i+1)))
			t.Run(client, func(t *testing.T) { checkConsumer(t, "MIHOMO_BIN", raw, "-t", "-f") })
		}
		requireWarpGroupOK(t, db.Model(&model.Setting{}).Where("key = ?", "subClashExt").Update("value", checksTemplate).Error)
	})
	setSharedChecks(t, false)
	if render("normal") != pair {
		t.Fatal("disabling shared checks changed recovery")
	}
	setSharedChecks(t, true)
	toggle(false)
	if PreviewClashChecks(1).Status != "shared" {
		t.Fatal("sharing did not resume")
	}
	setSharedChecks(t, false)
	if render("normal") != before {
		t.Fatal("disabling recovery did not restore the original YAML")
	}
}

func assertFilteredRecovery(t *testing.T, doc map[string]any, report ClashCheckReport) {
	t.Helper()
	groups := proxyGroupList(doc[groupsKey])
	if !report.Recovery || report.Status != "shared" || report.Before != 2*report.After || len(groups) != 4 {
		t.Fatalf("type filtering disabled sharing or recovery: %+v", report)
	}
	if groups[0][excludeTypeKey] != nil || !slices.Equal(proxyNames(groups[0]["proxies"]), []string{"Fast", "Hop #1"}) {
		t.Fatal("the selector should exclude the original fallback and keep the recovered WARP slot")
	}
	for _, g := range groups[1:3] {
		if g["proxies"] != nil || g[excludeTypeKey] != "Http|WireGuard" || !slices.Equal(proxyNames(g["use"]), []string{sharedProvider}) {
			t.Fatal("automatic checks should exclude the WARP slot and share the remaining proxies")
		}
	}
}

func assertRecoverySharing(t *testing.T, doc map[string]any, report ClashCheckReport, restricted bool) {
	t.Helper()
	providers := doc["proxy-providers"].(map[string]any)
	shared := providers[sharedProvider].(map[string]any)
	payload := proxyGroupList(shared["payload"])
	if report.Status != "shared" || !report.Recovery || len(providers) != 3 ||
		report.Before != 2*(len(payload)+1) || report.After != len(payload)+2 {
		t.Fatalf("unexpected checks with recovery: %+v", report)
	}
	groups := proxyGroupList(doc[groupsKey])
	for _, g := range groups[:3] {
		if !slices.Equal(proxyNames(g["use"]), []string{sharedProvider}) || g["filter"] == nil {
			t.Fatal("mixed group lost its provider or order")
		}
	}
	if groups[1]["interval"] != 30 || groups[2]["interval"] != 90 || shared["health-check"].(map[string]any)["interval"] != 60 {
		t.Fatal("shared and explicit probes must retain independent schedules")
	}
	delete(providers, sharedProvider)
	doc["proxies"] = payload
	assertWarpRecovery(t, doc, restricted)
}

func assertWarpRecovery(t *testing.T, doc map[string]any, restricted bool) {
	t.Helper()
	const name = "Hop #1"
	groups := proxyGroupList(doc[groupsKey])
	if len(groups) != 4 || !slices.Contains(proxyNames(groups[0]["proxies"]), name) {
		t.Fatal("lost public selector")
	}
	pair := groups[3]
	if pair["name"] != name || pair["type"] != "fallback" || pair["hidden"] != true || pair["url"] != nil ||
		pair["interval"] != nil || pair[emptyFallbackKey] != "REJECT" || pair["max-failed-times"] != 2 || pair["timeout"] != 15500 {
		t.Fatal("unexpected fallback settings")
	}
	assertWarpProviders(t, doc["proxy-providers"].(map[string]any), proxyNames(pair["use"]))
	var chains, direct int
	for _, proxy := range proxyGroupList(doc["proxies"]) {
		if proxy["name"] == name || proxy["type"] == "wireguard" {
			t.Fatal("duplicate registration in the public proxy list")
		}
		if proxy[dialerKey] == name {
			chains++
		} else if proxy["type"] == "vless" || proxy["type"] == "hysteria2" {
			direct++
		}
	}
	if chains != 2 || (direct == 0) != restricted {
		t.Fatal("incorrect direct or WARP-only route selection")
	}
}

func assertWarpProviders(t *testing.T, providers map[string]any, names []string) {
	t.Helper()
	if len(providers) != 2 || len(names) != 2 || names[0] == names[1] {
		t.Fatal("expected one primary and one reserve")
	}
	var first map[string]any
	for i, name := range names {
		provider := providers[name].(map[string]any)
		hc := provider["health-check"].(map[string]any)
		if provider["type"] != "inline" || hc["enable"] != (i == 0) || hc["interval"] != []int{3, 0}[i] ||
			hc["lazy"] != true || hc["url"] != warp.RecoveryCheckURL() || hc["timeout"] != 2400 {
			t.Fatal("unexpected probe schedule")
		}
		payload := proxyGroupList(provider["payload"])
		if len(payload) != 1 || payload[0]["private-key"] == nil || payload[0]["amnezia-wg-option"] == nil {
			t.Fatal("missing WARP credentials or AWG options")
		}
		adapter := maps.Clone(payload[0])
		delete(adapter, "name")
		if i == 1 && !reflect.DeepEqual(first, adapter) {
			t.Fatal("reserve does not reuse the same registration and parameters")
		}
		first = adapter
	}
}

func TestWarpRecoveryTemplateReferences(t *testing.T) {
	const raw = `proxies:
  - {type: wireguard, name: A}
  - {type: wireguard, name: B}
  - {type: wireguard, name: C}
  - {type: wireguard, name: D}
proxy-groups:
  - {type: select, name: Manual, include-all-providers: true, proxies: [A, B, C, D]}
  - {type: select, name: Pinned, empty-fallback: B, proxies: [DIRECT]}
  - {type: select, name: Filtered, exclude-type: 'http|WireGuard', proxies: [C, DIRECT]}
  - {type: fallback, name: WARP reserve 1, proxies: [A], timeout: 4200, max-failed-times: 4}
proxy-providers:
  WARP primary 1: {type: inline, payload: []}
rules: ["MATCH,A"]
`
	var doc map[string]any
	requireWarpGroupOK(t, yaml.Unmarshal([]byte(raw), &doc))
	addWarpRecovery(doc, map[string]bool{"A": true, "B": true, "C": true})
	groups := proxyGroupList(doc[groupsKey])
	if len(groups) != 6 || groups[4]["name"] != "A" || groups[5]["name"] != "C" || !slices.Equal(clashProxyNames(doc), []string{"B", "D"}) {
		t.Fatal("a local exclusion blocked recovery or a pinned adapter was replaced")
	}
	if !slices.Equal(proxyNames(groups[2]["proxies"]), []string{"DIRECT"}) || groups[2]["exclude-type"] != "http|WireGuard" {
		t.Fatal("filtered group exposed a recovered WARP slot")
	}
	if groups[3]["timeout"] != 4200 || groups[3]["max-failed-times"] != 4 {
		t.Fatal("recovery changed the user-defined fallback policy")
	}
	if groups[0][allProvidersKey] != nil || !slices.Equal(proxyNames(groups[0]["use"]), []string{"WARP primary 1"}) ||
		!slices.Equal(proxyNames(doc["rules"]), []string{"MATCH,A"}) {
		t.Fatal("unexpected changes to provider membership or rules")
	}
	for _, name := range proxyNames(groups[4]["use"]) {
		if !strings.HasSuffix(name, "-2") {
			t.Fatal("name collision with an existing provider or group")
		}
	}
}

func TestWarpRecoveryTypeExclusions(t *testing.T) {
	const template = `proxies:
  - {type: wireguard, name: A}
  - {type: wireguard, name: B}
  - {type: vless, name: Edge}
  - {type: vless, name: Edge via A, dialer-proxy: A}
  - {type: vless, name: Edge via B, dialer-proxy: B}
proxy-groups:
  - {type: select, name: Main, proxies: [Reserve], include-all-proxies: true}
  - {type: url-test, name: Fast, include-all-proxies: true, exclude-type: 'Http|wireGUARD', url: 'https://check.invalid/test', interval: 30}
  - {type: fallback, name: Reserve, include-all-proxies: true, exclude-type: 'WireGuard|Fallback', url: 'https://check.invalid/test', interval: 30}
  - {type: select, name: Tunnels, proxies: [Reserve, A, B], exclude-type: 'Vless|FALLBACK|Http'}
  - {type: select, name: Empty, proxies: [A, B], exclude-type: WireGuard, empty-fallback: REJECT}
  - {type: select, name: Default, proxies: [A], exclude-type: WireGuard}
rules: ["MATCH,Main"]
`
	var doc map[string]any
	requireWarpGroupOK(t, yaml.Unmarshal([]byte(template), &doc))
	requireWarpGroupOK(t, buildProxyGroups(doc, clashProxyNames(doc), true, true, nil))
	pairs := addWarpRecovery(doc, map[string]bool{"A": true, "B": true})
	groups := proxyGroupList(doc[groupsKey])
	if len(pairs) != 2 || len(groups) != 8 || len(doc[proxyProvidersKey].(map[string]any)) != 4 {
		t.Fatal("type exclusions must not disable either recovery pair")
	}
	for _, g := range groups[1:3] {
		if !slices.Equal(proxyNames(g["proxies"]), []string{"Edge", "Edge via A", "Edge via B"}) {
			t.Fatal("excluding WireGuard should keep both chains and omit only the slots")
		}
	}
	if !slices.Equal(proxyNames(groups[3]["proxies"]), []string{"A", "B"}) || groups[3]["exclude-type"] != "Vless|Http" {
		t.Fatal("excluding Fallback should hide the original fallback group and keep both WARP slots")
	}
	if !slices.Equal(proxyNames(groups[4]["proxies"]), []string{"REJECT"}) ||
		!slices.Equal(proxyNames(groups[5]["proxies"]), []string{"COMPATIBLE"}) {
		t.Fatal("unexpected empty group target")
	}
	report := shareClashChecks(doc, service.ClashChecks{Enabled: true, Interval: 60, Timeout: 5000}, pairs)
	if report.Status != "shared" || !report.Recovery || report.Before != 6 || report.After != 3 ||
		len(doc[proxyProvidersKey].(map[string]any)) != 5 {
		t.Fatalf("shared checks must coexist with both WARP pairs: %+v", report)
	}
}

func TestWarpRecoveryTypeExclusionsWithProvider(t *testing.T) {
	group := map[string]any{"proxies": []string{"A"}, excludeTypeKey: "WireGuard", "use": []string{"ExternalSource"}}
	resolveWarpTypeExclusions([]map[string]any{group}, map[string]bool{"A": true})
	if group["proxies"] != nil || group[excludeTypeKey] != "WireGuard" || !slices.Equal(proxyNames(group["use"]), []string{"ExternalSource"}) {
		t.Fatal("a provider-backed group must retain its source and filter without an extra fallback")
	}
}

func TestWarpRecoveryIndependentSlots(t *testing.T) {
	out := map[string]any{"proxies": []any{map[string]any{"name": "A", "type": "direct"}}}
	tunnels := []warp.Tunnel{
		{Name: "A", ClashRecovery: true, Proxy: map[string]any{"type": "wireguard", "port": 500}},
		{Name: "B", ClashRecovery: true, Proxy: map[string]any{"type": "wireguard", "port": 1701}},
		{Name: "C", Proxy: map[string]any{"type": "wireguard", "port": 4500}},
	}
	selected := make(map[string]bool)
	manual := addTunnels(out, nil, tunnels, nodeLabels{}, selected)
	out[groupsKey] = []any{map[string]any{"name": "Main", "type": "select", "include-all": true}}
	requireWarpGroupOK(t, buildProxyGroups(out, manual, true, true, manual))
	addWarpRecovery(out, selected)
	groups := proxyGroupList(out[groupsKey])
	providers := out["proxy-providers"].(map[string]any)
	if len(groups) != 3 || len(providers) != 4 || !slices.Equal(clashProxyNames(out), []string{"A", "C"}) ||
		groups[0][allProvidersKey] != nil || groups[0]["use"] != nil || len(proxyNames(groups[0]["proxies"])) != 4 {
		t.Fatal("include-all exposed internal adapters or lost public names")
	}
	for i, group := range groups[1:] {
		names := proxyNames(group["use"])
		if group["name"] != manual[i] || len(names) != 2 {
			t.Fatal("wrong public slot")
		}
		for _, key := range names {
			payload := proxyGroupList(providers[key].(map[string]any)["payload"])
			if payload[0]["port"] != tunnels[i].Proxy["port"] {
				t.Fatal("registration crossed into another pair")
			}
		}
	}
}

func TestShadowrocketIgnoresWarpRecovery(t *testing.T) {
	client, engine := srAssignedClient(t)
	srAssignedProfile(t, client, 1)
	path := ShadowrocketPreview(client.Id).Servers
	o := warp.Defaults()
	save := func() {
		srTestOK(t, warp.SaveProfile(database.GetDB(), warp.Profile{ID: 1, Tag: "Hop", Options: o}))
	}
	save()
	before := srRead(t, engine, path)
	o.ClashRecovery = new(true)
	save()
	if before == "" || before != srRead(t, engine, path) {
		t.Fatal("recovery changed the Shadowrocket subscription")
	}
}
