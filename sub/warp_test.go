package sub

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/alireza0/s-ui/warp"
)

func TestLocalChainIsNotANode(t *testing.T) {
	tunnel := warp.Tunnel{Inbounds: []uint{7}}
	local := chainProxy{owner: clashOwner{inbound: 7}}
	remote := chainProxy{owner: clashOwner{node: 7}}
	if !local.accepts(tunnel) || remote.accepts(tunnel) {
		t.Fatal("local and node IDs must be independent")
	}
}

func TestDialersReuseOneTunnelPerNumber(t *testing.T) {
	var origins []chainProxy
	var proxies []any
	var ids []uint
	for n := uint(1); n <= 10; n++ {
		p := map[string]any{"name": fmt.Sprintf("node-%d", n), "type": "hysteria2", "obfs": "gecko", "obfs-password": "test", "sni": "example.test", "port": 443}
		origins = append(origins, chainProxy{clashOwner{node: n, nodeLabel: p["name"].(string)}, p})
		proxies = append(proxies, p)
		ids = append(ids, n)
	}
	var tunnels []warp.Tunnel
	for n := 1; n <= 5; n++ {
		tunnels = append(tunnels, warp.Tunnel{Name: fmt.Sprintf("profile #%d", n), Proxy: map[string]any{"type": "wireguard", "udp": true}, Nodes: ids})
	}
	groups := []map[string]any{
		{"name": "profile #1", "type": "select", "proxies": []string{"DIRECT"}},
		{"name": "test", "type": "url-test", "include-all": true, "proxies": []string{"nested", "ALL"}},
		{"name": "nested", "type": "select", "proxies": []string{"Rules"}, "interval": 60},
		{"name": "Rules", "type": "select", "proxies": []string{"ALL"}},
		{"name": "backup", "type": "fallback", "filter": ".*"},
		{"name": "split", "type": "load-balance", "proxies": []string{"nested"}, "empty-fallback": "Rules"},
	}
	out := map[string]any{"proxies": proxies, "proxy-groups": groups}
	manual := addTunnels(out, origins, tunnels, nodeLabels{}, map[string]bool{})
	if len(manual) != 55 || manual[0] == "profile #1" {
		t.Fatal("count or name collision")
	}
	tags := slices.Clone(manual)
	for _, p := range origins {
		tags = append(tags, p.proxy["name"].(string))
	}
	if err := buildProxyGroups(out, tags, true, true, manual); err != nil {
		t.Fatal(err)
	}
	checkChains(t, proxyGroupList(out["proxies"]), origins)
	checkGroups(t, proxyGroupList(out["proxy-groups"]))
}

func checkChains(t *testing.T, result []map[string]any, origins []chainProxy) {
	t.Helper()
	if len(result) != 65 {
		t.Fatal(len(result))
	}
	for n := 0; n < 5; n++ {
		via := result[10+11*n]
		for i, source := range origins {
			chain := maps.Clone(result[11+11*n+i])
			if chain["dialer-proxy"] != via["name"] || source.proxy["dialer-proxy"] != nil {
				t.Fatal("wrong dialer")
			}
			if chain["name"] != source.owner.nodeLabel+" via "+via["name"].(string) {
				t.Fatal("chain missing its registration number")
			}
			delete(chain, "dialer-proxy")
			chain["name"] = source.proxy["name"]
			if !reflect.DeepEqual(chain, source.proxy) {
				t.Fatal("chain changed source")
			}
		}
	}
}

func checkGroups(t *testing.T, groups []map[string]any) {
	t.Helper()
	for _, g := range groups {
		checkGroup(t, g)
	}
}
func checkGroup(t *testing.T, g map[string]any) {
	t.Helper()
	names := proxyNames(g["proxies"])
	switch g["name"] {
	case "Rules":
		if len(names) != 65 {
			t.Fatal("manual choices missing")
		}
	case "test", "backup":
		want := 65
		if g["name"] == "test" {
			want++
		}
		if len(names) != want {
			t.Fatal("explicit automatic group lost allowed routes", names)
		}
	case "split":
		if g["empty-fallback"] != "REJECT" || !slices.Equal(names, []string{"nested"}) {
			t.Fatal("valid selector member or invalid fallback was not resolved")
		}
	case "nested":
		if g["interval"] != 60 {
			t.Fatal("explicit selector check changed")
		}
	}
}

func TestChainCompatibility(t *testing.T) {
	tunnel := warp.Tunnel{Name: "choice #1", Proxy: map[string]any{"udp": false}, Nodes: []uint{1}}
	for _, test := range []struct {
		id      uint
		kind    string
		allowed bool
	}{{1, "vless", true}, {1, "hysteria2", false}, {1, "tuic", false}, {2, "vless", false}, {0, "vless", false}} {
		p := chainProxy{clashOwner{node: test.id}, map[string]any{"type": test.kind}}
		if p.accepts(tunnel) != test.allowed {
			t.Fatal(test)
		}
	}
}
