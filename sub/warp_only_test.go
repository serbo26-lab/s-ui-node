package sub

import (
	"slices"
	"testing"

	"github.com/alireza0/s-ui/warp"
	"gopkg.in/yaml.v3"
)

// Clients with and without direct connections can share a single template.
// References to default groups must survive the last node being removed.
func TestWarpOnlyKeepsDefaultGroups(t *testing.T) {
	openClashTestSettings(t)
	s := &ClashService{tunnels: []warp.Tunnel{{Name: "mobile #1", Proxy: map[string]any{"type": "wireguard"}}}}
	const template = `proxy-groups:
  - name: Pinned
    type: select
    proxies: [DIRECT]
rules:
  - DOMAIN-SUFFIX,example.org,Auto
  - MATCH,Proxy
`
	doc, err := s.ConvertToClashMeta(&[]map[string]any{}, template)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := yaml.Unmarshal([]byte(doc), &result); err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, g := range proxyGroupList(result["proxy-groups"]) {
		got[g["name"].(string)] = proxyNames(g["proxies"])
	}
	for name, want := range map[string][]string{"Proxy": {"mobile #1"}, "Auto": {"REJECT"}, "Pinned": {"DIRECT"}} {
		if !slices.Equal(got[name], want) {
			t.Errorf("group %s: got %v, want %v", name, got[name], want)
		}
	}
}

func TestWarpOnlyNodeRetainsChainCredentialsWithoutDirectFallback(t *testing.T) {
	openClashTestSettings(t)
	base := ClashService{owners: clashOwners{{node: 1}, {node: 2}, {inbound: 3}}}
	tunnel := warp.Tunnel{Name: "Russia #1", Nodes: []uint{1}, Proxy: map[string]any{"type": "wireguard", "udp": true}}
	for _, tc := range []struct {
		name       string
		restricted bool
		tunnels    []warp.Tunnel
		chain      bool
	}{
		{"ordinary", false, []warp.Tunnel{tunnel}, true},
		{"restricted", true, []warp.Tunnel{tunnel}, true},
		{"ordinary again", false, []warp.Tunnel{tunnel}, true},
		{"no tunnel", true, nil, false},
		{"no UDP", true, []warp.Tunnel{{Name: tunnel.Name, Nodes: tunnel.Nodes, Proxy: map[string]any{"type": "wireguard"}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			renderer := base
			renderer.tunnels = tc.tunnels
			if tc.restricted {
				renderer.warpOnlyNodes = map[uint]bool{1: true}
			}
			doc := renderWarpOnlyFixture(t, &renderer)
			assertWarpOnlyRoutes(t, doc, tc.restricted, tc.chain)
		})
	}
}

func renderWarpOnlyFixture(t *testing.T, renderer *ClashService) map[string]any {
	t.Helper()
	const template = "proxy-groups:\n  - {name: Custom, type: select, proxies: [Poland, Local]}\n"
	outbounds := []map[string]any{
		{"tag": "Poland", "type": "hysteria2", "server": "pl.example", "server_port": 443, "password": "synthetic"},
		{"tag": "Germany", "type": "http", "server": "de.example", "server_port": 8080},
		{"tag": "Local", "type": "http", "server": "local.example", "server_port": 8080},
	}
	result, err := renderer.ConvertToClashMeta(&outbounds, template)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(result), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func assertWarpOnlyRoutes(t *testing.T, doc map[string]any, restricted, wantChain bool) {
	t.Helper()
	proxies := map[string]map[string]any{}
	for _, proxy := range proxyGroupList(doc["proxies"]) {
		proxies[proxy["name"].(string)] = proxy
	}
	chain := proxies["Poland via Russia #1"]
	if (chain != nil) != wantChain || (proxies["Poland"] == nil) != restricted || proxies["Germany"] == nil || proxies["Local"] == nil {
		t.Fatalf("wrong routes: %v", proxies)
	}
	if wantChain && (chain["password"] != "synthetic" || chain["server"] != "pl.example" || chain["port"] != 443 || chain[dialerKey] != "Russia #1") {
		t.Fatalf("chain lost credentials: %v", chain)
	}
	for _, group := range proxyGroupList(doc[groupsKey]) {
		if restricted && slices.Contains(proxyNames(group["proxies"]), "Poland") {
			t.Fatal("dangling direct group reference")
		}
	}
}
