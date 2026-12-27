package sub

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/warp"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"gopkg.in/yaml.v3"
)

// A single shared panel template must work for clients with different node
// publication policies and WARP availability, through the subscription URL.
const warpGroupTemplate = `mode: rule
proxy-groups:
  - {name: Rules, type: select, proxies: [Russia Auto, Reserve Auto, Main Auto, Mixed Auto]}
  - {name: GLOBAL, type: select, proxies: [Russia Auto, Reserve Auto, Main Auto, Mixed Auto]}
  - {name: AI, type: select, proxies: [Reserve Auto, Main Auto]}
  - {name: YouTube, type: select, proxies: [Main Auto, Reserve Auto]}
  - name: Russia Auto
    type: fallback
    hidden: true
    include-all-proxies: true
    filter: '^Russia #[0-9]+(-[0-9]+)*$'
  - name: Reserve Auto
    type: url-test
    hidden: true
    filter: ' via Russia( #[0-9]+)?(-[0-9]+)*$'
  - name: Main Auto
    type: url-test
    hidden: true
    proxies: [ALL]
    filter: '^(?!Russia #)(?!.* via Russia( |-|$)).*$'
  - name: Mixed Auto
    type: url-test
    hidden: true
    include-all-proxies: true
    filter: '^Poland|^Russia #'
    exclude-filter: ' via Russia( |-|$)'
rules:
  - "DOMAIN,direct.example.test,Poland"
  - "DOMAIN,chain.example.test,Poland via Russia"
  - "DOMAIN,tunnel.example.test,Russia #1"
  - MATCH,Rules
`

type warpHTTPCase struct {
	name, group string
	tunnel      bool
	direct      bool
}

func TestClashWarpGroupsThroughSubscriptionURL(t *testing.T) {
	antiProbingDB(t)
	cases := []warpHTTPCase{
		{"ordinary", "normal", true, true},
		{"restricted", "restricted", true, false},
		{"no-profile", "normal", false, true},
		{"no-restricted-profile", "restricted", false, false},
	}
	seedWarpGroupHTTP(t, cases)
	router, prefix := antiProbingSubEngine(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wr := httptest.NewRecorder()
			router.ServeHTTP(wr, httptest.NewRequest(http.MethodGet, prefix+tc.name+"?format=clash", nil))
			if wr.Code != http.StatusOK {
				t.Fatalf("subscription returned %d: %s", wr.Code, wr.Body.String())
			}
			assertWarpGroupHTTP(t, wr.Body.Bytes(), tc)
			checkConsumer(t, "MIHOMO_BIN", wr.Body.String(), "-t", "-f")
		})
	}
}

func TestManagedNodeSubscriptionNames(t *testing.T) {
	antiProbingDB(t)
	const client = "multiple"
	seedWarpGroupHTTP(t, []warpHTTPCase{{client, "normal", true, true}}, model.NodeInbound{
		Id: 2, NodeId: 1, Tag: "vless", Type: "vless", Enable: true, ConnectionKey: "fixture-vless",
		Options: json.RawMessage(`{"listen":"::","listen_port":8443}`),
	})

	plain, _, err := (&SubService{}).GetSubs(client)
	requireWarpGroupOK(t, err)
	links := *plain
	if decoded, err := base64.StdEncoding.DecodeString(links); err == nil {
		links = string(decoded)
	}
	if strings.Count(links+"\n", "#Poland\n") != 2 {
		t.Fatal("both subscription links should use the configured node name")
	}

	clash, _, err := (&ClashService{}).GetClash(client)
	requireWarpGroupOK(t, err)
	assertManagedClashNames(t, *clash)

	requireWarpGroupOK(t, database.GetDB().Create(&model.Setting{Key: "subJsonExt",
		Value: `{"final":"Poland","rules":[{"domain":["node.example"],"outbound":"Poland"}]}`}).Error)
	config, _, err := (&JsonService{}).GetJson(client, "json")
	requireWarpGroupOK(t, err)
	assertManagedNativeNames(t, *config)
	t.Run("Mihomo", func(t *testing.T) { checkConsumer(t, "MIHOMO_BIN", *clash, "-t", "-f") })
	t.Run("SingBox", func(t *testing.T) { checkConsumer(t, "SING_BOX_BIN", *config, "check", "-c") })
}

func assertManagedClashNames(t *testing.T, clash string) {
	t.Helper()
	var doc map[string]any
	requireWarpGroupOK(t, yaml.Unmarshal([]byte(clash), &doc))
	proxies := map[string]map[string]any{}
	for _, proxy := range proxyGroupList(doc["proxies"]) {
		proxies[proxy["name"].(string)] = proxy
	}
	for _, suffix := range []string{" #1", " #2"} {
		direct, chain := proxies["Poland"+suffix], proxies["Poland via Russia"+suffix]
		if direct == nil || chain[dialerKey] != "Russia #1" || chain["type"] != direct["type"] {
			t.Errorf("missing or mismatched direct and chained proxy with suffix %q", suffix)
		}
	}
	if proxies["Poland #1"]["type"] == proxies["Poland #2"]["type"] {
		t.Error("the two protocols must remain distinct")
	}
	for _, group := range proxyGroupList(doc[groupsKey]) {
		if group["name"] == "Reserve Auto" && !slices.Equal(proxyNames(group["proxies"]), []string{"Poland via Russia #1", "Poland via Russia #2"}) {
			t.Error("the chain filter lost a numbered entry")
		}
	}
	want := []string{"DOMAIN,direct.example.test,Poland #1", "DOMAIN,chain.example.test,Poland via Russia #1", "DOMAIN,tunnel.example.test,Russia #1", "MATCH,Rules"}
	if got := proxyNames(doc["rules"]); !slices.Equal(got, want) {
		t.Errorf("rules: got %v, want %v", got, want)
	}
}

func assertManagedNativeNames(t *testing.T, config string) {
	t.Helper()
	var native struct {
		Outbounds []struct{ Tag, Type string }
		Route     struct {
			Final string
			Rules []struct{ Outbound string }
		}
	}
	requireWarpGroupOK(t, json.Unmarshal([]byte(config), &native))
	names := map[string]string{}
	for _, out := range native.Outbounds {
		names[out.Tag] = out.Type
	}
	if names["Poland #1"] == "" || names["Poland #2"] == "" || names["Poland #1"] == names["Poland #2"] {
		t.Error("native subscription lost a protocol or changed the node label")
	}
	if native.Route.Final != "Poland #1" || len(native.Route.Rules) != 1 || native.Route.Rules[0].Outbound != "Poland #1" {
		t.Error("native rule or default route lost its node")
	}
}

func seedWarpGroupHTTP(t *testing.T, cases []warpHTTPCase, extra ...model.NodeInbound) {
	t.Helper()
	db := database.GetDB()
	for _, setting := range []model.Setting{
		{Key: "subClashExt", Value: warpGroupTemplate},
		{Key: "subClashNoDefGrp", Value: "true"},
		{Key: "subClashSprtAll", Value: "true"},
	} {
		requireWarpGroupOK(t, db.Create(&setting).Error)
	}
	requireWarpGroupOK(t, warp.SetIPLimitMode(db, false))
	// Fresh synthetic credentials; no live endpoint, registration or database.
	requireWarpGroupOK(t, warp.SaveProfile(db, warp.Profile{Tag: "Russia", Options: warp.Defaults()}))
	node := model.Node{Id: 1, Name: "Poland", Enable: true, LinkAddress: "poland.example",
		AgentProtocol: 2, AssignmentMode: model.NodeAssignmentWhole, TemplateTargetVersion: 1,
		ControlEpoch: "fixture-epoch", AppliedRevision: 1, AgentRunning: true}
	requireWarpGroupOK(t, db.Create(&node).Error)
	requireWarpGroupOK(t, db.Create(&model.NodeInbound{Id: 1, NodeId: 1, Tag: "hy2", Type: "hysteria2",
		Enable: true, ConnectionKey: "fixture",
		Options: json.RawMessage(`{"listen":"::","listen_port":443,"tls":{"enabled":true,"server_name":"poland.example"}}`)}).Error)
	for i := range extra {
		requireWarpGroupOK(t, db.Create(&extra[i]).Error)
	}
	requireWarpGroupOK(t, db.Create(&model.WarpChain{ProfileID: 1, NodeID: 1}).Error)
	requireWarpGroupOK(t, db.Create(&model.NodeGroup{NodeId: 1, Group: "restricted", WarpOnly: true}).Error)
	var grants []nodeagent.Grant
	for i, tc := range cases {
		grants = append(grants, seedWarpGroupClient(t, uint(i+1), tc))
	}
	snapshot, err := nodes.Compile(db, node)
	requireWarpGroupOK(t, err)
	snapshot.Deployment.Revision = 1
	data, err := json.Marshal(snapshot)
	requireWarpGroupOK(t, err)
	requireWarpGroupOK(t, db.Model(&node).Update("applied_snapshot", json.RawMessage(data)).Error)
	access, err := json.Marshal(nodeagent.AccessSnapshot{NodeID: 1, Epoch: node.ControlEpoch, Revision: 1, Clients: grants})
	requireWarpGroupOK(t, err)
	requireWarpGroupOK(t, db.Create(&model.NodeAccessState{NodeId: 1, AppliedRevision: 1, AppliedSnapshot: access}).Error)
}

func seedWarpGroupClient(t *testing.T, id uint, tc warpHTTPCase) nodeagent.Grant {
	t.Helper()
	db := database.GetDB()
	credential := json.RawMessage(fmt.Sprintf(`{"name":"fixture","password":"synthetic-%s"}`, tc.name))
	credentials := map[string]json.RawMessage{"hysteria2": credential,
		"vless": json.RawMessage(`{"uuid":"11111111-1111-4111-8111-111111111111"}`)}
	config, err := json.Marshal(credentials)
	requireWarpGroupOK(t, err)
	client := model.Client{Id: id, Name: tc.name, Group: tc.group, Enable: true, CreatedAt: 123,
		Inbounds: json.RawMessage(`[]`), Config: config, Links: externalSubTestLinks(t, []Link{{Type: "external", Uri: "http://germany.example:8080#Germany"}})}
	requireWarpGroupOK(t, db.Create(&client).Error)
	requireWarpGroupOK(t, db.Create(&model.ClientNode{ClientId: id, NodeId: 1, Active: true, Generation: 1}).Error)
	if tc.tunnel {
		seedWarpGroupRegistration(t, client)
	}
	return nodeagent.Grant{Name: fmt.Sprintf("client/%d/n1", id), All: true,
		Credentials: credentials}
}

func seedWarpGroupRegistration(t *testing.T, client model.Client) {
	t.Helper()
	db := database.GetDB()
	key, err := wgtypes.GeneratePrivateKey()
	requireWarpGroupOK(t, err)
	peer, err := wgtypes.GeneratePrivateKey()
	requireWarpGroupOK(t, err)
	// RFC documentation addresses, generated keys, and fictional provider data.
	data, err := json.Marshal(warp.Credentials{DeviceID: fmt.Sprintf("fixture-%d", client.Id),
		Token: "synthetic", License: "synthetic", PrivateKey: key.String(), PeerKey: peer.PublicKey().String(),
		IPv4: "192.0.2.2", IPv6: "2001:db8::2", Reserved: []int{1, 2, 3}, Host: "gateway.example", Port: 2408})
	requireWarpGroupOK(t, err)
	requireWarpGroupOK(t, db.Create(&model.WarpAssignment{ClientID: client.Id, ProfileID: 1}).Error)
	requireWarpGroupOK(t, db.Create(&model.WarpRegistration{ClientID: client.Id, ProfileID: 1, Number: 1,
		OwnerCreated: client.CreatedAt, Data: data}).Error)
}

func requireWarpGroupOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertWarpGroupHTTP(t *testing.T, raw []byte, tc warpHTTPCase) {
	t.Helper()
	var doc map[string]any
	requireWarpGroupOK(t, yaml.Unmarshal(raw, &doc))
	proxies := map[string]map[string]any{}
	for _, proxy := range proxyGroupList(doc["proxies"]) {
		proxies[proxy["name"].(string)] = proxy
	}
	const direct, chain, tunnel = "Poland", "Poland via Russia", "Russia #1"
	if (proxies[direct] != nil) != tc.direct || (proxies[chain] != nil) != tc.tunnel ||
		(proxies[tunnel] != nil) != tc.tunnel || proxies["Germany"] == nil {
		t.Fatal("unexpected client-specific routes")
	}
	assertWarpGroupCredentials(t, proxies[direct], proxies[chain], tc, tunnel)
	assertWarpGroupTargets(t, doc, tc)
	want := expectedWarpGroupMembers(tc, direct, chain, tunnel)
	for _, group := range proxyGroupList(doc[groupsKey]) {
		name := group["name"].(string)
		members, ok := want[name]
		if !ok || !slices.Equal(proxyNames(group["proxies"]), members) {
			t.Errorf("%s: got %v, want %v", name, group["proxies"], members)
		}
		if asBool(group["hidden"]) != (group["type"] != "select") {
			t.Errorf("unexpected visibility of %s", name)
		}
		delete(want, name)
	}
	if len(want) != 0 {
		t.Fatal("missing groups", want)
	}
}

// The same template must lose only the targets unavailable to this client.
func assertWarpGroupTargets(t *testing.T, doc map[string]any, tc warpHTTPCase) {
	t.Helper()
	var want []string
	if tc.direct {
		want = append(want, "DOMAIN,direct.example.test,Poland")
	}
	if tc.tunnel {
		want = append(want, "DOMAIN,chain.example.test,Poland via Russia", "DOMAIN,tunnel.example.test,Russia #1")
	}
	want = append(want, "MATCH,Rules")
	if got := proxyNames(doc["rules"]); !slices.Equal(got, want) {
		t.Errorf("rules: got %v, want %v", got, want)
	}
}

func assertWarpGroupCredentials(t *testing.T, direct, chain map[string]any, tc warpHTTPCase, tunnel string) {
	t.Helper()
	want := "synthetic-" + tc.name
	if tc.direct && direct["password"] != want {
		t.Fatal("direct route has different client credentials")
	}
	if tc.tunnel && (chain["password"] != want || chain[dialerKey] != tunnel) {
		t.Fatal("chain has different client credentials or dialer")
	}
}

func expectedWarpGroupMembers(tc warpHTTPCase, direct, chain, tunnel string) map[string][]string {
	russia, reserve, mixed := []string{"REJECT"}, []string{"REJECT"}, []string{}
	main := []string{"Germany"}
	if tc.direct {
		main = append([]string{direct}, main...)
		mixed = append(mixed, direct)
	}
	if tc.tunnel {
		russia, reserve = []string{tunnel}, []string{chain}
		mixed = append(mixed, tunnel)
	}
	if len(mixed) == 0 {
		mixed = []string{"REJECT"}
	}
	return map[string][]string{
		"Rules":  {"Russia Auto", "Reserve Auto", "Main Auto", "Mixed Auto"},
		"GLOBAL": {"Russia Auto", "Reserve Auto", "Main Auto", "Mixed Auto"},
		"AI":     {"Reserve Auto", "Main Auto"}, "YouTube": {"Main Auto", "Reserve Auto"},
		"Russia Auto": russia, "Reserve Auto": reserve, "Main Auto": main, "Mixed Auto": mixed,
	}
}
