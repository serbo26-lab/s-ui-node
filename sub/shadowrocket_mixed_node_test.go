package sub

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/warp"
	"gopkg.in/yaml.v3"
)

const srNodeOnly = `[{"profile_id":1,"node_id":1}]`

func srPublishMixedNode(t *testing.T, first, second *model.Client) {
	t.Helper()
	db := database.GetDB()
	node, _ := srAppliedNode(t, *first)
	srTestOK(t, db.Create(&model.ClientNode{ClientId: second.Id, NodeId: node.Id, Active: true, Generation: 1}).Error)
	access := nodeagent.AccessSnapshot{NodeID: 1, Epoch: node.ControlEpoch, Revision: 1}
	for _, client := range []*model.Client{first, second} {
		cred := map[string]json.RawMessage{}
		for i, kind := range []string{"vless", "vmess"} {
			cred[kind] = json.RawMessage(fmt.Sprintf(`{"uuid":"00000000-0000-4000-8000-%012d"}`, 10*client.Id+uint(i)))
		}
		access.Clients = append(access.Clients, nodeagent.Grant{Name: fmt.Sprintf("client/%d/n1", client.Id), All: true, Credentials: cred})
		data, err := json.Marshal(cred)
		srTestOK(t, err)
		client.Config = data
		client.Links = json.RawMessage("[]")
		client.Inbounds = json.RawMessage("[1]")
		srTestOK(t, db.Save(client).Error)
	}
	for i, kind := range []string{"vless", "vmess"} {
		id := uint(i + 2)
		name := fmt.Sprintf("other%d", id)
		entry := model.NodeInbound{Id: id, NodeId: 1, Type: kind, Enable: true, ConnectionKey: name, Tag: name, Options: json.RawMessage(fmt.Sprintf(`{"listen":"127.0.0.1","listen_port":%d}`, 14442+id))}
		srTestOK(t, db.Create(&entry).Error)
	}
	acl, err := json.Marshal(access)
	srTestOK(t, err)
	srTestOK(t, db.Model(&model.NodeAccessState{}).Where("node_id = 1").Update("applied_snapshot", json.RawMessage(acl)).Error)
	snapshot, err := nodes.Compile(db, node)
	srTestOK(t, err)
	snapshot.Deployment.Revision = 1
	body, err := json.Marshal(snapshot)
	srTestOK(t, err)
	srTestOK(t, db.Model(&node).Updates(map[string]any{"applied_revision": 1, "applied_snapshot": json.RawMessage(body)}).Error)
}

func srMixedClash(t *testing.T, c model.Client) string {
	t.Helper()
	body, _, err := (&ClashService{}).GetClash(c.Name)
	srTestOK(t, err)
	var list shadowrocketList
	srTestOK(t, yaml.Unmarshal([]byte(*body), &list))
	via := 0
	for _, p := range list.Proxies {
		if p[srDialerProxy] != nil {
			via++
		}
	}
	if via != 3 {
		t.Fatalf("expected all three independent Clash chains, got %d", via)
	}
	return *body
}

func TestShadowrocketMixedNodeClients(t *testing.T) {
	a, e := srAssignedClient(t)
	b := srSeed(t, "second")
	db := database.GetDB()
	srChainLocal(t, 1, "local")
	srPublishMixedNode(t, &a, &b)
	srAssignedProfile(t, a, 1)
	data, bKey := srSyntheticCredentials(t, 6)
	srTestOK(t, db.Create(&model.WarpAssignment{ClientID: b.Id, ProfileID: 1}).Error)
	reg := model.WarpRegistration{ClientID: b.Id, OwnerCreated: b.CreatedAt, ProfileID: 1, Number: 1, Data: data}
	srTestOK(t, db.Create(&reg).Error)
	srTestOK(t, warp.SaveChains(db, srNodeOnly))
	first, second := ShadowrocketPreview(a.Id), ShadowrocketPreview(b.Id)
	before := srRead(t, e, first.Servers)
	srChainRows(t, e, first.Servers, 5)
	clashA, clashB := srMixedClash(t, a), srMixedClash(t, b)
	rules := srRead(t, e, first.Rules)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srNodeOnly})
	if srMixedClash(t, a) != clashA || srMixedClash(t, b) != clashB {
		t.Fatal("Shadowrocket changed Clash")
	}
	for _, c := range []model.Client{a, b} {
		info := ShadowrocketPreview(c.Id)
		if !slices.Equal(info.Issues, []string{"node.1:chain.transport", "node.1:chain.protocol", "warp:chain"}) {
			t.Fatalf("incompatible targets not accounted for: %v", info.Issues)
		}
		rows := srChainRows(t, e, info.Servers, 3)
		srCheckChain(t, rows[1], rows[2])
		wantID := fmt.Sprintf("00000000-0000-4000-8000-%012d", 10*c.Id)
		if rows[0]["server"] != "local.invalid" || rows[0][srDialerProxy] != nil || rows[1]["port"] != 14443 || rows[1]["uuid"] != wantID || (rows[2]["private-key"] == bKey) != (c.Id == b.Id) {
			t.Error("wrong target, identity or tunnel scope")
		}
	}
	control := srRead(t, e, first.Servers)
	// A valid registration of the other client must not act as a substitute.
	srTestOK(t, db.Delete(&reg).Error)
	srExpectList(t, e, second.Servers, 200, "local.invalid")
	srTestOK(t, db.Model(&b).Update("inbounds", json.RawMessage("[]")).Error)
	srExpectList(t, e, second.Servers, 400)
	if srRead(t, e, first.Servers) != control || srRead(t, e, first.Rules) != rules {
		t.Fatal("control client changed")
	}
	srTestOK(t, db.Create(&reg).Error)
	restored := srChainRows(t, e, second.Servers, 2)
	srCheckChain(t, restored[0], restored[1])
	srTestOK(t, warp.SaveChains(db, "[]"))
	if srRead(t, e, first.Servers) != control {
		t.Fatal("removing Clash policy altered Shadowrocket")
	}
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: "[]"})
	if srRead(t, e, first.Servers) != before {
		t.Fatal("explicit release did not restore direct membership")
	}
}
