package sub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/warp"
	"gopkg.in/yaml.v3"
)

const srLocalRule = `[{"profile_id":1,"inbound_id":1}]`
const srPlainWS = `"transport":{"type":"ws","path":"/demo"}`

func srChainLocal(t *testing.T, id uint, tag string) {
	t.Helper()
	row := model.Inbound{Id: id, Tag: tag, Enable: true, Type: "vless", Addrs: json.RawMessage("[]"), OutJson: json.RawMessage(srDependencyRecord(false, tag, srPlainWS))}
	srTestOK(t, database.GetDB().Create(&row).Error)
}

func srAssignedProfile(t *testing.T, c model.Client, count uint) {
	t.Helper()
	db := database.GetDB()
	options, err := json.Marshal(warp.Defaults())
	srTestOK(t, err)
	srTestOK(t, db.Create(&model.WarpProfile{ID: 1, Tag: "Hop", Options: options}).Error)
	srTestOK(t, db.Create(&model.WarpAssignment{ClientID: c.Id, ProfileID: 1}).Error)
	for i := uint(1); i <= count; i++ {
		data, _ := srSyntheticCredentials(t, int(i))
		srTestOK(t, db.Create(&model.WarpRegistration{ClientID: c.Id, OwnerCreated: c.CreatedAt, ProfileID: 1, Number: i, Data: data}).Error)
	}
}

func srChainRows(t *testing.T, e http.Handler, url string, n int) []map[string]any {
	t.Helper()
	var doc shadowrocketList
	srTestOK(t, yaml.Unmarshal([]byte(srRead(t, e, url)), &doc))
	if len(doc.Proxies) != n {
		t.Fatalf("expected %d proxies, got %d", n, len(doc.Proxies))
	}
	seen := map[string]bool{}
	for _, p := range doc.Proxies {
		name := srString(p, "name")
		if seen[name] || name == "" {
			t.Fatal("empty or duplicate name")
		}
		seen[name] = true
	}
	return doc.Proxies
}

func srCheckChain(t *testing.T, row, hop map[string]any) {
	t.Helper()
	if row["type"] != "vless" || row["udp"] != false || row["network"] != "ws" || row[srDialerProxy] != hop["name"] || row["name"] == hop["name"] {
		t.Fatal("missing or incorrect chain reference")
	}
	if hop["type"] != "wireguard" || hop["udp"] != true || hop["amnezia-wg-option"] == nil || hop[srDialerProxy] != nil {
		t.Fatal("incorrect tunnel")
	}
}

func srOtherFormats(t *testing.T, c model.Client) [3]string {
	t.Helper()
	link, _, err := (&SubService{}).GetSubs(c.Name)
	srTestOK(t, err)
	native, _, err := (&JsonService{}).GetJson(c.Name, "json")
	srTestOK(t, err)
	clash, _, err := (&ClashService{}).GetClash(c.Name)
	srTestOK(t, err)
	return [3]string{*link, *native, *clash}
}

func TestShadowrocketChainNamesAndIsolation(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "target")
	srChainLocal(t, 2, "independent")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1,2,1]")).Error)
	srAssignedProfile(t, c, 1)
	srAssignLinks(t, c, Link{Type: "external", Uri: srTestVLESS + "ws#Hop%20%231"})
	info := ShadowrocketPreview(c.Id)
	before := srRead(t, e, info.Servers)
	rules := srRead(t, e, info.Rules)
	if !info.ExperimentalAWG || strings.Contains(before, "experimentalAWG") || strings.Contains(rules, "amnezia-wg-option") {
		t.Fatal("WARP compatibility notice must stay in the admin preview")
	}
	control := srOtherFormats(t, c)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	rows := srChainRows(t, e, info.Servers, 4)
	if rows[0]["server"] != "independent.invalid" || rows[1]["name"] != "Hop #1" || rows[3]["name"] != "Hop #1-2" || rows[2]["server"] != "target.invalid" {
		t.Errorf("wrong order or duplicate resolution: %q, %q, %q, %q", rows[0]["name"], rows[1]["name"], rows[2]["name"], rows[3]["name"])
	}
	srCheckChain(t, rows[2], rows[3])
	if srOtherFormats(t, c) != control || srRead(t, e, info.Rules) != rules {
		t.Fatal("other formats changed")
	}
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: "[]"})
	if srRead(t, e, info.Servers) != before {
		t.Fatal("removing explicit opt-in should restore original YAML")
	}
}

func TestShadowrocketChainWithdrawal(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "restricted")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	srAssignedProfile(t, c, 1)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	info := ShadowrocketPreview(c.Id)
	rows := srChainRows(t, e, info.Servers, 2)
	srCheckChain(t, rows[0], rows[1])
	other := srSeed(t, "other")
	srTestOK(t, db.Model(&other).Updates(map[string]any{"links": json.RawMessage("[]"), "inbounds": json.RawMessage("[1]")}).Error)
	srExpectList(t, e, ShadowrocketPreview(other.Id).Servers, 400)
	state, err := warp.ReadStatus(db, c.Id)
	srTestOK(t, err)
	srTestOK(t, warp.QueueRevocation(db, warp.RevokeCommand{Client: c.Id, Profile: 1, Number: 1, Action: "remove", Revision: state.Entries[0].Revision}))
	srExpectList(t, e, info.Servers, 400)
	if !slices.Equal(ShadowrocketPreview(c.Id).Issues, []string{"local.1:chain.unavailable"}) {
		t.Fatal("incorrect missing-hop reason")
	}
	srAssignLinks(t, c, Link{Type: "external", Uri: srTestHY2})
	srExpectList(t, e, info.Servers, 200, "hy.invalid")
	srTestOK(t, db.Model(&c).Update("enable", false).Error)
	srAssertDenied(t, e, info)
}

func srChainNode(t *testing.T, c model.Client, id uint) {
	t.Helper()
	db := database.GetDB()
	node := model.Node{Id: id, Name: fmt.Sprintf("lab%d", id), Enable: true, AgentRunning: true, LinkAddress: fmt.Sprintf("node%d.invalid", id), AgentProtocol: 2, AssignmentMode: model.NodeAssignmentWhole, ControlEpoch: "fixture", TemplateTargetVersion: 1}
	grant := model.ClientNode{ClientId: c.Id, NodeId: id, Active: true, Generation: 1}
	in := model.NodeInbound{Id: id, NodeId: id, Tag: fmt.Sprintf("ws%d", id), Type: "vless", Enable: true, ConnectionKey: fmt.Sprintf("lab%d", id), Options: json.RawMessage(`{"listen":"127.0.0.1","listen_port":14443,"transport":{"type":"ws","path":"/demo"}}`)}
	acl := nodeagent.AccessSnapshot{NodeID: uint64(id), Epoch: node.ControlEpoch, Revision: 1, Clients: []nodeagent.Grant{{Name: fmt.Sprintf("client/%d/n1", c.Id), All: true, Credentials: map[string]json.RawMessage{"vless": json.RawMessage(srTestID)}}}}
	data, err := json.Marshal(acl)
	srTestOK(t, err)
	for _, obj := range []any{&node, &grant, &in, &model.NodeAccessState{NodeId: id, AppliedRevision: 1, AppliedSnapshot: data}} {
		srTestOK(t, db.Create(obj).Error)
	}
	snapshot, err := nodes.Compile(db, node)
	srTestOK(t, err)
	snapshot.Deployment.Revision = 1
	data, err = json.Marshal(snapshot)
	srTestOK(t, err)
	srTestOK(t, db.Model(&node).Updates(map[string]any{"applied_revision": 1, "applied_snapshot": json.RawMessage(data)}).Error)
}

func TestShadowrocketChainManyAssignments(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "local1")
	srChainLocal(t, 2, "local2")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[2,1]")).Error)
	srAssignedProfile(t, c, 3)
	srTestOK(t, db.Create(&ipmodel.ClientRule{ClientID: c.Id, CreatedAt: c.CreatedAt, Limit: 2}).Error)
	srTestOK(t, warp.SetIPLimitMode(db, true))
	targets := []warp.ShadowrocketTarget{{ProfileID: 1, InboundID: 1}, {ProfileID: 1, InboundID: 2}}
	hosts := []string{"local2.invalid", "local1.invalid"}
	for id := uint(1); id <= 10; id++ {
		srChainNode(t, c, id)
		targets = append(targets, warp.ShadowrocketTarget{ProfileID: 1, NodeID: id})
		hosts = append(hosts, fmt.Sprintf("node%d.invalid", id))
	}
	raw, err := json.Marshal(targets)
	srTestOK(t, err)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: string(raw)})
	info := ShadowrocketPreview(c.Id)
	if info.Count != 26 || len(info.Issues) > 0 {
		t.Errorf("count %d issues %v", info.Count, info.Issues)
	}
	rows := srChainRows(t, e, info.Servers, 26)
	for i, host := range hosts {
		for j := range 2 {
			row := rows[2*i+j]
			srCheckChain(t, row, rows[2*len(hosts)+j])
			if row["server"] != host {
				t.Fatalf("wrong target at %d", i)
			}
		}
	}
	srTestOK(t, db.Model(&model.ClientNode{}).Where("client_id = ? AND node_id = ?", c.Id, 2).Update("active", false).Error)
	srChainRows(t, e, info.Servers, 24)
}

func TestShadowrocketChainEligibility(t *testing.T) {
	for _, tc := range []struct{ name, kind, fields, override, want string }{
		{"node-protocol", "vmess", srPlainWS, "", "chain.protocol"},
		{"plain-tcp", "vless", "", "", "chain.transport"},
		{"upgrade", "vless", `"transport":{"type":"httpupgrade"}`, "", "chain.transport"},
		{"tls", "vless", srPlainWS + `,"tls":{"enabled":true}`, "", "chain.tls"},
		{"udp", "vless", srPlainWS + `,"udp":true`, "", "chain.udp"},
		{"packet", "vless", srPlainWS + `,"packet_encoding":"xudp"`, "", "chain.udp"},
		{"network", "vless", srPlainWS + `,"network":"udp"`, "", "chain.udp"},
		{"client-udp", "vless", srPlainWS, `"udp":true`, "chain.udp"},
		{"client-mux", "vless", srPlainWS, `"multiplex":{"enabled":true}`, "unsupported.multiplex"},
		{"nested", "vless", srPlainWS + `,"chain":"hop"`, `"chain":""`, "unsupported.chain"},
		{"client-detour", "vless", srPlainWS, `"detour":"hop"`, "unsupported.detour"},
		{"client-dialer", "vless", srPlainWS, `"Dialer_Proxy":"hop"`, "unsupported.dialer-proxy"},
		{"flow", "vless", srPlainWS + `,"flow":"xtls-rprx-vision"`, "", "chain.flow"},
		{"explicit-tcp", "vless", srPlainWS + `,"udp":false`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := shadowrocketList{chains: newSRChainPlan([]warp.ShadowrocketTarget{{ProfileID: 1, NodeID: 3}})}
			in := model.Inbound{Id: 4, SourceNodeID: 3, Type: tc.kind, Addrs: json.RawMessage("[]"), OutJson: json.RawMessage(srDependencyRecord(false, "test", tc.fields))}
			client := model.Client{Config: json.RawMessage(`{"vless":{` + tc.override + "}}")}
			l.inbound(&in, &client, "")
			srAssertEligibility(t, &l, tc.want)
		})
	}
}

func srAssertEligibility(t *testing.T, l *shadowrocketList, want string) {
	t.Helper()
	if len(l.Proxies) != 0 {
		t.Fatal("direct target emitted")
	}
	if want == "" {
		if len(l.chains.pending) != 1 || len(l.issues) != 0 {
			t.Fatal("expected a pending chain")
		}
		return
	}
	if !slices.Equal(l.issues, []string{"node.3:" + want}) || len(l.chains.pending) != 0 {
		t.Fatalf("expected %s, got %v", want, l.issues)
	}
}

func TestShadowrocketChainMissingHop(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "target")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	srAssignedProfile(t, c, 1)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	info := ShadowrocketPreview(c.Id)
	for _, tc := range []struct {
		udp, awg bool
		issue    string
	}{{false, true, "chain.hop_udp"}, {true, false, "chain.awg"}} {
		o := warp.Defaults()
		o.UDP = tc.udp
		o.Noise, o.Initial, o.Timings, o.Extensions = tc.awg, tc.awg, tc.awg, tc.awg
		opts, err := json.Marshal(o)
		srTestOK(t, err)
		srTestOK(t, db.Model(&model.WarpProfile{}).Where("id = ?", 1).Update("options", json.RawMessage(opts)).Error)
		if !slices.Equal(ShadowrocketPreview(c.Id).Issues, []string{"local.1:" + tc.issue}) {
			t.Fatal("incorrect hop issue")
		}
		srExpectList(t, e, info.Servers, 200, o.Server)
	}
	srTestOK(t, db.Where("id = ?", 1).Delete(&model.WarpProfile{}).Error)
	srExpectList(t, e, info.Servers, 400)
	srTestOK(t, db.Model(&model.Setting{}).Where("key = ?", warp.ShadowrocketChainSetting).Update("value", "null").Error)
	srExpectList(t, e, info.Servers, 400)
	if ShadowrocketPreview(c.Id).Problem != "unavailable" {
		t.Fatal("ignored invalid settings")
	}
}

func TestShadowrocketChainProfileIdentity(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "target")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	srAssignedProfile(t, c, 0)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	info := ShadowrocketPreview(c.Id)
	srExpectList(t, e, info.Servers, 400)
	opts, err := json.Marshal(warp.Defaults())
	srTestOK(t, err)
	data, _ := srSyntheticCredentials(t, 3)
	srTestOK(t, db.Create(&model.WarpProfile{ID: 2, Tag: "Other", Options: opts}).Error)
	srTestOK(t, db.Create(&model.WarpAssignment{ClientID: c.Id, ProfileID: 2}).Error)
	srTestOK(t, db.Create(&model.WarpRegistration{ClientID: c.Id, OwnerCreated: c.CreatedAt, ProfileID: 2, Number: 1, Data: data}).Error)
	srExpectList(t, e, info.Servers, 200, warp.Defaults().Server)
	if !slices.Equal(ShadowrocketPreview(c.Id).Issues, []string{"local.1:chain.unavailable"}) {
		t.Fatal("different profile accepted")
	}
}
