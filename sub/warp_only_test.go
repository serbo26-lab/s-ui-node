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
