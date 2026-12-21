package sub

import (
	"slices"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"gopkg.in/yaml.v3"
)

func TestClashBuiltinsKeepTheirMeaning(t *testing.T) {
	openClashTestSettings(t)
	const template = `rules:
  - MATCH,PASS
`
	var imports []Link
	builtin := []string{"PASS", "PASS-RULE", "REJECT-DROP", "COMPATIBLE", "REJECT", "DIRECT", "GLOBAL"}
	for _, name := range append(builtin, "PASS-2", "pass") {
		imports = append(imports, Link{Type: "external", Uri: "http://one.example:8811#" + name})
	}
	raw := externalSubTestLinks(t, imports)
	out, _ := (&LinkService{}).GetExternalOutboundsForClash(&raw)
	if len(out) != len(imports) {
		t.Fatal("missing imported routes")
	}
	s := ClashService{owners: clashOwners{{node: 1}}, tunnels: []warp.Tunnel{{Name: "mobile #1", Proxy: map[string]any{"type": "wireguard"}, Nodes: []uint{1}}}}
	first, err := s.ConvertToClashMeta(&out, template)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.ConvertToClashMeta(&out, template)
	if err != nil || first != again {
		t.Fatal("unstable rendering")
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(first), &doc); err != nil {
		t.Fatal(err)
	}
	routes := proxyGroupList(doc["proxies"])
	if len(routes) != len(imports)+2 || !slices.Equal(proxyNames(doc["rules"]), []string{"MATCH,PASS"}) {
		t.Fatal("rule or chain changed")
	}
	checkReservedNames(t, builtin, routes, proxyGroupList(doc[groupsKey]))
}
func checkReservedNames(t *testing.T, builtin []string, routes, groups []map[string]any) {
	t.Helper()
	names := make(map[string]bool)
	for _, p := range routes {
		name := p["name"].(string)
		if slices.Contains(builtin, name) || names[name] {
			t.Errorf("reserved or repeated name %q", name)
		}
		names[name] = true
	}
	if !names["pass"] || routes[len(routes)-1][dialerKey] != "mobile #1" {
		t.Fatal("case or dialer changed")
	}
	for _, g := range groups {
		if g["name"] == "Auto" && !slices.Contains(proxyNames(g["proxies"]), routes[0]["name"].(string)) {
			t.Fatal("missing renamed proxy")
		}
	}
}

func TestClashImportedSubscriptionReservedName(t *testing.T) {
	antiProbingDB(t)
	server := externalSubTestServer(t, `{"outbounds":[{"type":"http","tag":"PASS","server":"one.example","server_port":80}]}`)
	c := model.Client{Name: "imported", Enable: true, Config: []byte("{}"), Inbounds: []byte("[]"), Links: externalSubTestLinks(t, []Link{{Type: "sub", Uri: server.URL}})}
	if err := database.GetDB().Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	result, _, err := (&ClashService{}).GetClash(c.Name)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(*result), &doc); err != nil {
		t.Fatal(err)
	}
	routes := proxyGroupList(doc["proxies"])
	if len(routes) != 1 || routes[0]["name"] != "PASS-2" {
		t.Fatal("unexpected imported route")
	}
}
