package sub

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	singJSON "github.com/sagernet/sing/common/json"
	"gopkg.in/yaml.v3"
)

func TestImportedNamesProtectExistingSuffixes(t *testing.T) {
	raw := externalSubTestLinks(t, []Link{
		{Type: "external", Uri: "http://one.example:8080#Example"},
		{Type: "external", Uri: "http://two.example:8080#Example-1"},
		{Type: "external", Uri: "http://three.example:8080#Example"},
		{Type: "external", Uri: "http://four.example:8080#Example-1"},
	})
	svc := &LinkService{}
	for _, parse := range []func(*json.RawMessage) ([]map[string]any, []string){svc.GetExternalOutbounds, svc.GetExternalOutboundsForClash} {
		out, tags := parse(&raw)
		if !slices.Equal(tags, []string{"Example", "Example-1", "Example-2", "Example-1-1"}) {
			t.Errorf("wrong numbered tags %v", tags)
		}
		for i, tag := range tags {
			if out[i]["tag"] != tag {
				t.Errorf("tag mismatch at %d", i)
			}
		}
	}
}

func TestJSONPreservesIndependentDetoursOnSharedNames(t *testing.T) {
	antiProbingDB(t)
	db := database.GetDB()
	in := model.Inbound{Id: 1, Type: "http", Tag: "east", Enable: true, Options: json.RawMessage(`{"listen_port":8001}`), Addrs: json.RawMessage("[]"), OutJson: json.RawMessage(`{"type":"http","tag":"east","server":"local.example","server_port":8001}`)}
	if err := db.Create(&in).Error; err != nil {
		t.Fatal(err)
	}
	upstream := externalSubTestServer(t, `{"outbounds":[
  {"type":"http","tag":"west","server":"secondary.example","server_port":8011,"detour":"east"},
  {"type":"http","tag":"east","server":"gateway.example","server_port":8012}]}`)
	c := model.Client{Name: "mixed", Enable: true, Config: json.RawMessage(`{"http":{}}`), Inbounds: json.RawMessage("[1]"), Links: externalSubTestLinks(t, []Link{
		{Type: "external", Uri: "http://manual.example:8003#direct"},
		{Type: "sub", Uri: upstream.URL},
	})}
	if err := db.Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	result, _, err := (&JsonService{}).GetJson(c.Name, "json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := singJSON.UnmarshalExtendedContext[option.Options](include.Context(t.Context()), []byte(*result)); err != nil {
		t.Errorf("sing-box could not load the generated subscription: %v", err)
	}
	var config struct{ Outbounds []map[string]any }
	if err := json.Unmarshal([]byte(*result), &config); err != nil {
		t.Fatal(err)
	}
	names, targets := map[string]bool{}, map[string]string{}
	var via string
	for _, p := range config.Outbounds {
		name := p["tag"].(string)
		if names[name] {
			t.Errorf("duplicate outbound %q", name)
		}
		names[name] = true
		if host, ok := p["server"].(string); ok {
			targets[host] = name
		}
		if p["server"] == "secondary.example" {
			via, _ = p["detour"].(string)
		}
	}
	if len(targets) != 4 || via == "" || targets["gateway.example"] != via || targets["local.example"] == via {
		t.Errorf("imported detour no longer targets its own gateway: via %q targets %v", via, targets)
	}
}

func TestClashSeparatesTemplateNodeAndWarpNames(t *testing.T) {
	openClashTestSettings(t)
	const template = `proxies:
  - {name: West, type: http, server: template.example, port: 8080}
proxy-groups:
  - {name: East, type: select, proxies: [West]}
rules:
  - MATCH,Proxy
`
	s := &ClashService{owners: clashOwners{{node: 1}, {node: 2}}, tunnels: []warp.Tunnel{{Name: "West #1", Proxy: map[string]any{"type": "wireguard"}, Nodes: []uint{1}}}}
	var routes []map[string]any
	for i, name := range []string{"West", "East", "Proxy", "DIRECT", "West #1", "West"} {
		routes = append(routes, map[string]any{"tag": name, "type": "http", "server": "node.example", "server_port": 8010 + i})
	}
	result, err := s.ConvertToClashMeta(&routes, template)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(result), &doc); err != nil {
		t.Fatal(err)
	}
	ps := proxyGroupList(doc["proxies"])
	checkGeneratedProxyNames(t, ps, proxyGroupList(doc["proxy-groups"]))
	var dialer, via string
	if len(ps) != 9 {
		t.Fatalf("expected 9 routes, got %d", len(ps))
	}
	for _, p := range ps {
		if p["type"] == "wireguard" {
			dialer = p["name"].(string)
		}
		if ref, ok := p[dialerKey].(string); ok {
			via = ref
			if p["port"] != 8010 {
				t.Fatal("chain changed node")
			}
		}
	}
	if via == "" || via != dialer || ps[0]["name"] != "West" {
		t.Fatal("chain or static name changed")
	}
}

func checkGeneratedProxyNames(t *testing.T, proxies, groups []map[string]any) {
	t.Helper()
	used := map[string]bool{"DIRECT": true}
	for _, g := range groups {
		used[g["name"].(string)] = true
	}
	for _, p := range proxies {
		name := p["name"].(string)
		if used[name] {
			t.Errorf("name already in use: %q", name)
		}
		used[name] = true
	}
}

func TestManagedMixedNodeNames(t *testing.T) {
	openClashTestSettings(t)
	in := &model.Inbound{SourceNodeID: 1, Type: "mixed", Tag: "West", Addrs: json.RawMessage("[]"),
		OutJson: json.RawMessage(`{"type":"mixed","tag":"West","server":"one.example","server_port":80}`)}
	var renderer ClashService
	out, _, err := (&JsonService{}).getOutbounds(json.RawMessage("{}"), []*model.Inbound{in}, "", renderer.owners.capture)
	requireWarpGroupOK(t, err)
	renderer.tunnels = []warp.Tunnel{{Name: "East #2", Nodes: []uint{1}, Proxy: map[string]any{"type": "wireguard"}}}
	result, err := renderer.ConvertToClashMeta(out, `proxies:
  - {name: Upstream, type: http, server: proxy.example, port: 80, dialer-proxy: West}
proxy-groups:
  - {name: Choose, type: select, proxies: [West, "West #2"]}
  - {name: Chain, type: select, proxies: [DIRECT, "West via East #2"], default-selected: "West via East #2"}
rules:
  - MATCH,West
`)
	requireWarpGroupOK(t, err)
	var doc map[string]any
	requireWarpGroupOK(t, yaml.Unmarshal([]byte(result), &doc))
	want := []string{"Upstream", "West #1", "West #2", "East #2", "West #1 via East #2", "West #2 via East #2"}
	if got := clashProxyNames(doc); !slices.Equal(got, want) {
		t.Errorf("names: got %v, want %v", got, want)
	}
	if proxyGroupList(doc["proxies"])[0][dialerKey] != "West #1" {
		t.Error("template dialer lost its node")
	}
	for _, group := range proxyGroupList(doc[groupsKey]) {
		if group["name"] == "Chain" && group["default-selected"] != "West #1 via East #2" {
			t.Errorf("chain selection: %v", group["default-selected"])
		}
		if group["name"] == "Choose" && !slices.Equal(proxyNames(group["proxies"]), want[1:3]) {
			t.Errorf("wrong selector targets: %v", group["proxies"])
		}
	}
	if !slices.Equal(proxyNames(doc["rules"]), []string{"MATCH,West #1"}) {
		t.Error("the catch-all lost its node")
	}
}

func TestManagedNodeNumbersSkipLiteralNames(t *testing.T) {
	labels := nodeLabels{"East": {name: "East"}, "East-2": {name: "East"}, "East #1": {name: "East #1"}}
	tags := []string{"East", "East-2", "East #1"}
	renamed := labels.number(tags, map[string]bool{"East #1": true, "East #3": true})
	if !slices.Equal(tags, []string{"East #2", "East #4", "East #1"}) {
		t.Fatalf("reserved names displaced: %v", tags)
	}
	if aliases := labels.aliases(renamed); len(aliases) != 1 || aliases["East"] != "East #2" {
		t.Errorf("unexpected template aliases %v", aliases)
	}
}

func TestMixedAndSingleAddressNamesAlsoStayUnique(t *testing.T) {
	var inputs []*model.Inbound
	for _, p := range []struct{ kind, tag string }{
		{"http", "shared-socks"}, {"mixed", "shared"}, {"http", "shared-http"}, {"http", "shared-socks"},
	} {
		body, err := json.Marshal(map[string]any{"type": p.kind, "tag": p.tag, "server": "one.example", "server_port": 80})
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, &model.Inbound{Type: p.kind, Tag: p.tag, OutJson: body, Addrs: json.RawMessage("[]")})
	}
	out, tags, err := (&JsonService{}).getOutbounds(json.RawMessage("{}"), inputs, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, tag := range *tags {
		if seen[tag] || (*out)[i]["tag"] != tag {
			t.Errorf("duplicate or misaligned tag %q", tag)
		}
		seen[tag] = true
	}
	if len(*out) != 5 || len(*tags) != 5 {
		t.Fatal("missing connection")
	}
}
