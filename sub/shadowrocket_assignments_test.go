package sub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/warp"
	"gopkg.in/yaml.v3"
)

const srTestVLESS = "vless://00000000-0000-4000-8000-000000000022@direct.invalid:443?type="
const srTestHY2 = "hysteria2://example@hy.invalid:443"
const srTestID = `{"uuid":"00000000-0000-4000-8000-000000000022"}`

func srTestOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func srAssignedClient(t *testing.T) (model.Client, http.Handler) {
	t.Helper()
	antiProbingDB(t)
	client := srSeed(t, "assigned")
	client.Links = json.RawMessage("[]")
	client.Config = json.RawMessage(`{"vless":` + srTestID + "}")
	srTestOK(t, database.GetDB().Save(&client).Error)
	srSave(t, map[string]string{"subURI": "https://list.invalid/sub/", "subShadowrocket": "true", "subShadowrocketConf": "[Rule]\nFINAL,PROXY\n"})
	engine, _ := antiProbingSubEngine(t)
	return client, engine
}

func srAssignLinks(t *testing.T, c model.Client, rows ...Link) {
	t.Helper()
	data, err := json.Marshal(append([]Link{}, rows...))
	srTestOK(t, err)
	srTestOK(t, database.GetDB().Model(&c).Update("links", json.RawMessage(data)).Error)
}

func srExpectList(t *testing.T, engine http.Handler, address string, status int, hosts ...string) {
	t.Helper()
	for range 2 {
		res := srRequest(engine, "GET", address)
		if res.Code != status {
			t.Errorf("GET returned %d, want %d", res.Code, status)
			return
		}
		if status == http.StatusBadRequest {
			if res.Body.String() != "Error!" || res.Header().Get("Profile-Title") != "" || res.Header().Get("Subscription-Title") != "" {
				t.Error("conversion failure disclosed metadata")
			}
			continue
		}
		srCheckHosts(t, res.Body.Bytes(), hosts)
	}
}

func srCheckHosts(t *testing.T, body []byte, hosts []string) {
	t.Helper()
	var doc shadowrocketList
	srTestOK(t, yaml.Unmarshal(body, &doc))
	if len(doc.Proxies) != len(hosts) || doc.Proxies == nil {
		t.Errorf("expected %d servers, got %d", len(hosts), len(doc.Proxies))
		return
	}
	for i, host := range hosts {
		if doc.Proxies[i]["server"] != host {
			t.Errorf("wrong or stale server at position %d", i)
		}
	}
}

func TestShadowrocketDirectAndRemoteConversion(t *testing.T) {
	client, engine := srAssignedClient(t)
	xhttp := srTestVLESS + "xhttp"
	srAssignLinks(t, client, Link{Type: "external", Uri: xhttp})
	info := ShadowrocketPreview(client.Id)
	if !slices.Equal(info.Issues, []string{"external.1:transport"}) {
		t.Error("expected transport code only")
	}
	srExpectList(t, engine, info.Servers, 400)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprintln(w, xhttp)
	}))
	defer server.Close()
	srAssignLinks(t, client, Link{Type: "sub", Uri: server.URL})
	preview := ShadowrocketPreview(client.Id)
	if !slices.Equal(preview.Issues, []string{"external.1:deferred"}) || srRequest(engine, "HEAD", info.Servers).Code != 200 || calls.Load() != 0 {
		t.Fatal("preview or HEAD fetched the source")
	}
	srExpectList(t, engine, info.Servers, 400)
	if calls.Load() != 2 {
		t.Fatal("remote list was cached")
	}
	srAssignLinks(t, client, Link{Type: "external", Uri: srTestHY2 + "?keepalive=300"})
	srExpectList(t, engine, info.Servers, 400)
	if !slices.Equal(ShadowrocketPreview(client.Id).Issues, []string{"external.1:unsupported.keepalive"}) {
		t.Error("expected a safe, specific keepalive reason")
	}
	srAssignLinks(t, client, Link{Type: "external", Uri: srTestHY2})
	srExpectList(t, engine, info.Servers, 200, "hy.invalid")
}

func TestShadowrocketUnsupportedAssignmentIsNotWithdrawal(t *testing.T) {
	client, engine := srAssignedClient(t)
	address := ShadowrocketPreview(client.Id).Servers
	first := Link{Type: "external", Uri: srTestVLESS + "ws"}
	last := Link{Type: "external", Uri: srTestHY2}
	for _, uri := range []string{srTestVLESS + "synthetic-unsupported", "not a link", srTestVLESS + "ws&dialer-proxy=missing", srTestVLESS + "ws&detour=hidden", "wireguard://bad.invalid:443"} {
		bad := Link{Type: "external", Uri: uri}
		srAssignLinks(t, client, first, bad, last)
		srExpectList(t, engine, address, 200, "direct.invalid", "hy.invalid")
		srAssignLinks(t, client, bad)
		srExpectList(t, engine, address, 400)
	}
	srAssignLinks(t, client)
	srExpectList(t, engine, address, 200)
	srAssignLinks(t, client, last)
	srExpectList(t, engine, address, 200, "hy.invalid")
}

func TestShadowrocketLocalConversionRecovery(t *testing.T) {
	client, engine := srAssignedClient(t)
	db := database.GetDB()
	in := model.Inbound{Id: 1, Type: "vless", Enable: true, Tag: "demo", Addrs: json.RawMessage("[]")}
	srTestOK(t, db.Model(&client).Update("inbounds", json.RawMessage("[1]")).Error)
	address := ShadowrocketPreview(client.Id).Servers
	for _, kind := range []string{"ws", "xhttp", "ws"} {
		in.OutJson = json.RawMessage(fmt.Sprintf(`{"type":"vless","tag":"local","server":"local.invalid","server_port":443,"transport":{"type":%q,"path":"/demo"}}`, kind))
		srTestOK(t, db.Save(&in).Error)
		if kind == "ws" {
			srExpectList(t, engine, address, 200, "local.invalid")
			continue
		}
		if !slices.Equal(ShadowrocketPreview(client.Id).Issues, []string{"local.1:transport"}) {
			t.Error("missing local transport reason")
		}
		srExpectList(t, engine, address, 400)
	}
	srTestOK(t, db.Model(&in).Update("enable", false).Error)
	srExpectList(t, engine, address, 200)
	srTestOK(t, db.Model(&in).Updates(map[string]any{"enable": true, "out_json": json.RawMessage(`{}`)}).Error)
	srExpectList(t, engine, address, 400)
}

func srAppliedNode(t *testing.T, c model.Client) (model.Node, model.ClientNode) {
	t.Helper()
	db := database.GetDB()
	node := model.Node{Id: 1, Name: "test", Enable: true, AgentRunning: true, LinkAddress: "node.invalid", AgentProtocol: 2, AssignmentMode: model.NodeAssignmentWhole, ControlEpoch: "fixture", TemplateTargetVersion: 1}
	grant := model.ClientNode{ClientId: c.Id, NodeId: node.Id, Active: true, Generation: 1}
	srTestOK(t, db.Create(&node).Error)
	srTestOK(t, db.Create(&grant).Error)
	in := model.NodeInbound{Id: 1, NodeId: node.Id, Tag: "example", Type: "vless", Enable: true, ConnectionKey: "fixture", Options: json.RawMessage(`{"listen":"127.0.0.1","listen_port":14443,"transport":{"type":"ws","path":"/demo"}}`)}
	srTestOK(t, db.Create(&in).Error)
	acl := nodeagent.AccessSnapshot{NodeID: 1, Epoch: node.ControlEpoch, Revision: 1, Clients: []nodeagent.Grant{{Name: fmt.Sprintf("client/%d/n1", c.Id), All: true, Credentials: map[string]json.RawMessage{"vless": json.RawMessage(srTestID)}}}}
	body, err := json.Marshal(acl)
	srTestOK(t, err)
	srTestOK(t, db.Create(&model.NodeAccessState{NodeId: node.Id, AppliedRevision: 1, AppliedSnapshot: body}).Error)
	return node, grant
}

func TestShadowrocketConfirmedNodeConversion(t *testing.T) {
	client, engine := srAssignedClient(t)
	db := database.GetDB()
	node, grant := srAppliedNode(t, client)
	address := ShadowrocketPreview(client.Id).Servers
	srExpectList(t, engine, address, 200)
	snapshot, err := nodes.Compile(db, node)
	srTestOK(t, err)
	snapshot.Deployment.Revision = 1
	body, err := json.Marshal(snapshot)
	srTestOK(t, err)
	publish := func(data []byte) {
		t.Helper()
		srTestOK(t, db.Model(&node).Updates(map[string]any{"applied_revision": 1, "applied_snapshot": json.RawMessage(data)}).Error)
	}
	publish(body)
	srExpectList(t, engine, address, 200, "node.invalid")
	publish([]byte(strings.ReplaceAll(string(body), `"ws"`, `"xhttp"`)))
	if !slices.Equal(ShadowrocketPreview(client.Id).Issues, []string{"node.1:transport"}) {
		t.Error("missing node transport reason")
	}
	srExpectList(t, engine, address, 400)
	srAssignLinks(t, client, Link{Type: "external", Uri: srTestHY2})
	srExpectList(t, engine, address, 200, "hy.invalid")
	publish(body)
	srExpectList(t, engine, address, 200, "node.invalid", "hy.invalid")
	srTestOK(t, db.Model(&grant).Where("client_id = ? AND node_id = ?", client.Id, node.Id).Update("active", false).Error)
	srAssignLinks(t, client)
	srExpectList(t, engine, address, 200)
}

func TestShadowrocketPendingAndInformationalOnly(t *testing.T) {
	client, engine := srAssignedClient(t)
	db := database.GetDB()
	options, err := json.Marshal(warp.Defaults())
	srTestOK(t, err)
	profile := model.WarpProfile{Tag: "pending", Options: options}
	srTestOK(t, db.Create(&profile).Error)
	srTestOK(t, db.Create(&model.WarpAssignment{ClientID: client.Id, ProfileID: profile.ID}).Error)
	srTestOK(t, db.Create(&model.WarpRegistration{ClientID: client.Id, ProfileID: profile.ID, OwnerCreated: client.CreatedAt, Number: 1, Action: "register"}).Error)
	srExpectList(t, engine, ShadowrocketPreview(client.Id).Servers, 200)
	var list shadowrocketList
	for range 101 {
		list.note("warp", "chain")
	}
	if list.conversionFailed {
		t.Fatal("notice treated as failed conversion")
	}
	list.reject("local", "invalid")
	if !list.conversionFailed || len(list.issues) != 100 {
		t.Fatal("display cap hid conversion failure")
	}
}

func TestShadowrocketRevocationDuringDownload(t *testing.T) {
	client, engine := srAssignedClient(t)
	db := database.GetDB()
	for _, change := range []map[string]any{
		{"expiry": 1}, {"volume": 2, "down": 2}, {"links": json.RawMessage("[]")},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if err := db.Model(&model.Client{}).Where("id = ?", client.Id).Updates(change).Error; err != nil {
				t.Error(err)
			}
			fmt.Fprintln(w, "https://previous.invalid:443")
		}))
		srAssignLinks(t, client, Link{Type: "sub", Uri: server.URL})
		address := ShadowrocketPreview(client.Id).Servers
		res := srRequest(engine, "GET", address)
		server.Close()
		if res.Code != 400 || res.Body.String() != "Error!" {
			t.Fatal("served data after access changed")
		}
		srTestOK(t, db.Model(&client).Updates(map[string]any{"expiry": 0, "volume": 0, "down": 0, "links": json.RawMessage("[]")}).Error)
		srExpectList(t, engine, address, 200)
	}
}

func TestShadowrocketMalformedRowAndChainedOutbound(t *testing.T) {
	client, engine := srAssignedClient(t)
	address := ShadowrocketPreview(client.Id).Servers
	broken := json.RawMessage(`[{"type":"external","uri":123},{"type":"external","uri":"https://retained.invalid:443"}]`)
	srTestOK(t, database.GetDB().Model(&client).Update("links", broken).Error)
	srExpectList(t, engine, address, 200, "retained.invalid")
	var list shadowrocketList
	list.remoteContent(`{"outbounds":[{"type":"http","server":"a.invalid","server_port":80,"dialer-proxy":"missing"},{"type":"hysteria2","server":"b.invalid","server_port":443,"password":"demo","tls":{"enabled":true},"keepalive":300}]}`, "external")
	if len(list.Proxies) != 0 || !slices.Equal(list.issues, []string{"external:unsupported.dialer-proxy", "external:unsupported.keepalive"}) {
		t.Fatal("chain or required option lost")
	}
}

func TestShadowrocketWebSocketControl(t *testing.T) {
	var list shadowrocketList
	list.externalURI(srTestVLESS+"ws&path=%2Fdemo&host=edge.invalid", "external")
	if len(list.Proxies) != 1 || list.Proxies[0]["network"] != "ws" {
		t.Fatal("missing standalone WebSocket")
	}
	options, _ := list.Proxies[0]["ws-opts"].(map[string]any)
	headers, _ := options["headers"].(map[string]any)
	if options["path"] != "/demo" || headers["Host"] != "edge.invalid" {
		t.Fatal("WebSocket parameters changed")
	}
}
