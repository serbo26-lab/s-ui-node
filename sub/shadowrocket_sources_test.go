package sub

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"gopkg.in/yaml.v3"
)

func TestShadowrocketExternalRefresh(t *testing.T) {
	antiProbingDB(t)
	client := srSeed(t, "external-only")
	db := database.GetDB()
	var requests atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch requests.Add(1) {
		case 1:
			value := "vless://00000000-0000-4000-8000-000000000003@first.invalid:443?security=tls&packetEncoding=xudp&allowInsecure=0#list"
			fmt.Fprint(w, base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(value))))
		case 2:
			fmt.Fprint(w, `{"outbounds":[{"type":"direct"},{"type":"trojan","server":"next.invalid","server_port":443,"password":"demo","tls":{"enabled":true}},{"type":"trojan","server":"chain.invalid","server_port":443,"password":"demo","detour":"unknown"}]}`)
		case 3:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			if err := db.Model(&model.Client{}).Where("id = ?", client.Id).Update("enable", false).Error; err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, "trojan://demo@revoked.invalid:443?security=tls#old")
		}
	}))
	defer remote.Close()
	links, _ := json.Marshal([]Link{{Type: "sub", Uri: remote.URL}, {Type: "external", Uri: "https://accepted.invalid:443#manual"}})
	if err := db.Model(&client).Update("links", json.RawMessage(links)).Error; err != nil {
		t.Fatal(err)
	}
	srSave(t, map[string]string{"subURI": "https://list.invalid/sub/", "subShadowrocket": "true", "subShadowrocketConf": "[Rule]\nFINAL,PROXY\n"})
	engine, _ := antiProbingSubEngine(t)
	info := ShadowrocketPreview(client.Id)
	srRead(t, engine, info.Install)
	r := srRead(t, engine, info.Rules)
	if srRequest(engine, "HEAD", info.Servers).Code != 200 || requests.Load() != 0 || len(info.Issues) != 1 {
		t.Fatal("unexpected preview fetch")
	}
	srCheckRemoteRefresh(t, engine, info, r)
	if srRequest(engine, "GET", info.Servers).Code != 400 {
		t.Fatal("access revoked during generation")
	}
	srAssertDenied(t, engine, info)
	if requests.Load() != 4 {
		t.Fatal("revoked client fetched a remote list")
	}
}

func TestShadowrocketRejectsLossyAndMalformed(t *testing.T) {
	list := &shadowrocketList{}
	const base = "vless://00000000-0000-4000-8000-000000000099@host.invalid:443?"
	for _, uri := range []string{base + "type=xhttp", base + "security=reality", base + "security=tls&pinSHA256=x", base + "security=tls&insecure=1&allowInsecure=false", base + "security=tls&security=none", base + "detour=hop", base + "udp=unexpected", base + "type=quic", base + "token-shaped-key=value", "vless://bad@host.invalid:443", "hysteria2://demo@hy.invalid:443?mport=9000-1000", "hysteria2://demo@hy.invalid:443?obfs=salamander", "wireguard://host.invalid:443", "not a URL"} {
		list.externalURI(uri, "external")
	}
	if len(list.Proxies) != 0 || len(list.issues) != 14 || strings.Contains(strings.Join(list.issues, " "), "token-shaped") {
		t.Fatal("invalid links or raw diagnostics")
	}
	list.externalURI(base+"type=grpc&serviceName=demo&security=reality&pbk=sample&sid=0123&fp=chrome&sni=sni.invalid&flow=xtls-rprx-vision&udp=0#PROXY", "external")
	if len(list.Proxies) != 1 {
		t.Fatal("valid record lost")
	}
	p := list.Proxies[0]
	if p["udp"] != false || p["name"] == "PROXY" || p["flow"] != "xtls-rprx-vision" || p["servername"] != "sni.invalid" || p["client-fingerprint"] != "chrome" || p["grpc-opts"].(map[string]any)["grpc-service-name"] != "demo" {
		t.Fatal("wrong VLESS projection")
	}
	list.externalURI("hysteria2://demo@hy.invalid:443?sni=hy.test&alpn=h3&obfs=salamander&obfs-password=lab&mport=2000-2048&hop-interval=10s&fastopen=false#Hy", "external")
	if len(list.Proxies) != 2 {
		t.Fatal("hy2 lost")
	}
	p = list.Proxies[1]
	if p["obfs-password"] != "lab" || p["ports"] != "2000-2048" || p["fast-open"] != false || p["hop-interval"] != int64(10) {
		t.Fatal("hy2 options lost")
	}
}

func TestShadowrocketWarpPolicyAndChainSeparation(t *testing.T) {
	antiProbingDB(t)
	client := srSeed(t, "warp-only")
	client.Links = nil
	db := database.GetDB()
	add := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	oldKey := srSeedWarpChains(t, client, add)
	a := srCheckWarpProxies(t, client, 2)
	if !bytes.Equal(a, srCheckWarpProxies(t, client, 2)) || !bytes.Contains(a, []byte(oldKey)) {
		t.Fatal("unstable refresh")
	}
	add(&ipmodel.ClientRule{ClientID: client.Id, CreatedAt: client.CreatedAt, Limit: 2})
	if err := warp.SetIPLimitMode(db, true); err != nil {
		t.Fatal(err)
	}
	srCheckWarpProxies(t, client, 4)
	data, nextKey := srSyntheticCredentials(t, 99)
	if err := db.Model(&model.WarpRegistration{}).Where("client_id = ? AND profile_id = ? AND number = ?", client.Id, 1, 1).Update("data", data).Error; err != nil {
		t.Fatal(err)
	}
	b := srCheckWarpProxies(t, client, 4)
	if bytes.Contains(b, []byte(oldKey)) || !bytes.Contains(b, []byte(nextKey)) {
		t.Fatal("key replacement failed")
	}
	if err := db.Where("profile_id = ?", 1).Delete(&model.WarpChain{}).Error; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, srCheckWarpProxies(t, client, 4)) {
		t.Fatal("Clash target deletion changed Shadowrocket")
	}
}

func srSyntheticCredentials(t *testing.T, idx int) (json.RawMessage, string) {
	t.Helper()
	key, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(warp.Credentials{DeviceID: fmt.Sprint(idx), Token: "internal", License: "lab", PrivateKey: key.String(), IPv4: "192.0.2.4", IPv6: "2001:db8::4", PeerKey: key.PublicKey().String(), Reserved: []int{1, 2, 3}, Host: "test.invalid", Port: 2408})
	return data, key.String()
}

func srSeedWarpChains(t *testing.T, client model.Client, add func(any)) string {
	t.Helper()
	o := warp.Defaults()
	o.UDP = false
	o.I1 = "synthetic"
	options, _ := json.Marshal(o)
	var oldKey string
	for id := uint(1); id <= 2; id++ {
		add(&model.WarpProfile{ID: id, Tag: fmt.Sprintf("T%d", id), Options: options})
		add(&model.WarpAssignment{ClientID: client.Id, ProfileID: id})
		for slot := uint(1); slot <= 3; slot++ {
			data, key := srSyntheticCredentials(t, int(id*10+slot))
			if id == 1 && slot == 1 {
				oldKey = key
			}
			add(&model.WarpRegistration{ClientID: client.Id, OwnerCreated: client.CreatedAt, ProfileID: id, Number: slot, Data: data})
		}
	}
	for id := uint(1); id <= 10; id++ {
		add(&model.WarpChain{ProfileID: 1, NodeID: id})
	}
	for id := uint(1); id <= 2; id++ {
		add(&model.WarpInboundChain{ProfileID: 1, InboundID: id})
	}
	return oldKey
}

func srCheckWarpProxies(t *testing.T, client model.Client, count int) []byte {
	t.Helper()
	list, err := shadowrocketServers(&client, true)
	if err != nil || len(list.Proxies) != count || len(list.issues) == 0 || list.issues[0] != "warp:chain" {
		t.Fatal("unexpected count or missing chain warning")
	}
	for _, p := range list.Proxies {
		if p["udp"] != false || p["amnezia-wg-option"] == nil || p["dialer-proxy"] != nil {
			t.Fatal("changed tunnel semantics")
		}
	}
	doc, err := list.yaml()
	var node yaml.Node
	if err != nil || yaml.Unmarshal(doc, &node) != nil {
		t.Fatal("bad YAML")
	}
	srCheckYAMLTree(t, &node)
	return doc
}

func srCheckYAMLTree(t *testing.T, n *yaml.Node) {
	t.Helper()
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		t.Fatal("anchor or alias")
	}
	for _, child := range n.Content {
		srCheckYAMLTree(t, child)
	}
}

func TestShadowrocketUnavailableSourceAndRecovery(t *testing.T) {
	antiProbingDB(t)
	client := srSeed(t, "one-source")
	var available atomic.Bool
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !available.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, "https://recovered.invalid:443#manual")
	}))
	defer remote.Close()
	links, _ := json.Marshal([]Link{{Type: "sub", Uri: remote.URL}})
	if err := database.GetDB().Model(&client).Update("links", json.RawMessage(links)).Error; err != nil {
		t.Fatal(err)
	}
	srSave(t, map[string]string{"subURI": "https://list.invalid/sub/", "subShadowrocket": "true", "subShadowrocketConf": "[Rule]\nFINAL,PROXY\n"})
	engine, _ := antiProbingSubEngine(t)
	info := ShadowrocketPreview(client.Id)
	rules := srRead(t, engine, info.Rules)
	if srRequest(engine, "GET", info.Servers).Code != 400 {
		t.Fatal("temporary failure cleared list")
	}
	available.Store(true)
	if !strings.Contains(srRead(t, engine, info.Servers), "recovered.invalid") || rules != srRead(t, engine, info.Rules) {
		t.Fatal("recovery failed")
	}
}

func TestShadowrocketInvalidRemoteContent(t *testing.T) {
	antiProbingDB(t)
	client := srSeed(t, "refresh-content")
	var body atomic.Value
	var calls atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, body.Load().(string))
	}))
	defer remote.Close()
	assign := func(links ...Link) {
		t.Helper()
		data, err := json.Marshal(append([]Link{}, links...))
		if err != nil {
			t.Fatal(err)
		}
		if err := database.GetDB().Model(&client).Update("links", json.RawMessage(data)).Error; err != nil {
			t.Fatal(err)
		}
	}
	source := Link{Type: "sub", Uri: remote.URL}
	assign(source)
	srSave(t, map[string]string{"subURI": "https://list.invalid/sub/", "subShadowrocket": "true", "subShadowrocketConf": "[Rule]\nFINAL,PROXY\n"})
	engine, _ := antiProbingSubEngine(t)
	info := ShadowrocketPreview(client.Id)
	rules := srRead(t, engine, info.Rules)
	check := func(label, content, want string) {
		t.Helper()
		body.Store(content)
		res := srRequest(engine, "GET", info.Servers)
		srCheckRemoteResult(t, label, want, res)
	}
	const page = "<!doctype html><html>Error</html>"
	check("first", "https://old.invalid:443", "old.invalid")
	check("HTML 200", page, "failure")
	check("text 200", "not a subscription", "failure")
	check("restored", "https://new.invalid:443", "new.invalid")
	check("HTML with example", "<html>\nhttps://old.invalid:443\n</html>", "failure")
	check("broken JSON", `{"outbounds":[`, "failure")
	check("empty JSON list", `{"outbounds":[]}`, "failure")
	check("no usable rows", `{"outbounds":[{"type":"direct"}]}`, "failure")
	check("mixed lines", "ignored\nhttps://mixed.invalid:443\nbad", "mixed.invalid")
	check("mixed JSON", `{"outbounds":[false,{"type":"http","server":"partial.invalid","server_port":80}]}`, "partial.invalid")
	manual := Link{Type: "external", Uri: "https://manual.invalid:443"}
	assign(manual, source)
	check("other assignment", page, "manual.invalid")
	assign(source, manual)
	check("other assignment reversed", "bad content", "manual.invalid")
	assign(source)
	check("manual revoked", page, "failure")
	before := calls.Load()
	assign()
	check("removed", "https://old.invalid:443", "")
	if before != calls.Load() || srRead(t, engine, info.Rules) != rules {
		t.Fatal("fetched a removed source or changed independent rules")
	}
}

func TestShadowrocketVMessNumbers(t *testing.T) {
	for _, tc := range []struct {
		name, aid, port string
		want            int
		issue           string
	}{
		{"number", "16", "443", 16, ""},
		{"string", `"16"`, "443", 16, ""},
		{"string port", `"16"`, `"443"`, 16, ""},
		{"zero", "0", "443", 0, ""},
		{"string zero", `"0"`, "443", 0, ""},
		{"omitted", "", "443", 0, ""},
		{"max", `"65535"`, "443", 65535, ""},
		{"negative", "-1", "443", 0, "invalid.aid"},
		{"fraction", "16.5", "443", 0, "invalid.aid"},
		{"rounded", "16.0000000000000001", "443", 0, "invalid.aid"},
		{"overflow", `"65536"`, "443", 0, "invalid.aid"},
		{"text", `"word"`, "443", 0, "invalid.aid"},
		{"empty", `""`, "443", 0, "invalid.aid"},
		{"null", "null", "443", 0, "invalid.aid"},
		{"bool", "true", "443", 0, "invalid.aid"},
		{"bad port", "16", `"x"`, 0, "invalid.port"},
		{"zero port", "16", "0", 0, "invalid.port"},
		{"overflow port", "16", "65536", 0, "invalid.port"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := `{"add":"edge.invalid","id":"00000000-0000-4000-8000-000000000001","net":"tcp","port":` + tc.port
			if tc.aid != "" {
				data += `,"aid":` + tc.aid
			}
			var list shadowrocketList
			list.externalURI("vmess://"+base64.StdEncoding.EncodeToString([]byte(data+"}")), "vmess")
			srCheckVMess(t, list, tc.want, tc.issue)
		})
	}
}

func TestShadowrocketVMessRemoteJSON(t *testing.T) {
	const prefix = `{"type":"vmess","server":"edge.invalid","uuid":"00000000-0000-4000-8000-000000000001","server_port":"443","alter_id":`
	var list shadowrocketList
	list.remoteContent(`{"outbounds":[`+prefix+`"invalid"},`+prefix+`"16"}]}`, "list")
	if len(list.Proxies) != 1 || list.Proxies[0]["alterId"] != 16 || list.Proxies[0]["port"] != float64(443) ||
		strings.Join(list.issues, ",") != "list:invalid.alter_id" {
		t.Fatal("expected one numeric VMess result and one invalid alter_id")
	}
}

func srCheckRemoteRefresh(t *testing.T, engine http.Handler, info ShadowrocketInfo, r string) {
	t.Helper()
	for _, expected := range []string{"first.invalid", "next.invalid", ""} {
		s := srRead(t, engine, info.Servers)
		if !strings.Contains(s, "accepted.invalid") || !strings.Contains(s, expected) || strings.Contains(s, "chain.invalid") || srRead(t, engine, info.Rules) != r {
			t.Fatal("unexpected refresh result")
		}
		if expected == "first.invalid" && (!strings.Contains(s, "packet-encoding: xudp") || !strings.Contains(s, "skip-cert-verify: false")) {
			t.Fatal("packet or TLS flags lost")
		}
		if expected == "" && strings.Contains(s, "next.invalid") {
			t.Fatal("served stale data")
		}
	}
}

func srCheckRemoteResult(t *testing.T, label, want string, res *httptest.ResponseRecorder) {
	t.Helper()
	if want == "failure" {
		if res.Code != http.StatusBadRequest || strings.Contains(res.Body.String(), "proxies:") {
			t.Errorf("%s: failed source returned %d instead of rejection", label, res.Code)
		}
		return
	}
	var doc shadowrocketList
	if res.Code != http.StatusOK || yaml.Unmarshal(res.Body.Bytes(), &doc) != nil {
		t.Errorf("%s: expected YAML, status %d", label, res.Code)
		return
	}
	if want == "" {
		if strings.TrimSpace(res.Body.String()) != "proxies: []" {
			t.Error("removed assignments must clear the list")
		}
	} else if len(doc.Proxies) != 1 || doc.Proxies[0]["server"] != want {
		t.Errorf("%s: stale or missing records", label)
	}
}

func srCheckVMess(t *testing.T, list shadowrocketList, want int, issue string) {
	t.Helper()
	if issue != "" {
		if len(list.Proxies) != 0 || strings.Join(list.issues, ",") != "vmess:"+issue {
			t.Fatalf("want rejection %s, got %v", issue, list.issues)
		}
		return
	}
	doc, err := list.yaml()
	var decoded shadowrocketList
	if err != nil || yaml.Unmarshal(doc, &decoded) != nil || len(decoded.Proxies) != 1 {
		t.Fatalf("expected one VMess row, got %v", list.issues)
	}
	proxy := decoded.Proxies[0]
	if proxy["alterId"] != want || proxy["port"] != 443 {
		t.Errorf("alterId=%#v, port=%#v", proxy["alterId"], proxy["port"])
	}
}
