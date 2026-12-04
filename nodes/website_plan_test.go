package nodes

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodewebsite"
)

func TestWebsitePlanUsesConfirmedPortsWithoutMutatingState(t *testing.T) {
	db, node, _ := fixture(t)
	var in model.NodeInbound
	requireNodeTestSuccess(t, db.First(&in, 1).Error)
	in.Options = json.RawMessage(`{"listen":"::","listen_port":8443,"tls":{"enabled":true,"reality":{"enabled":true}}}`)
	requireNodeTestSuccess(t, db.Save(&in).Error)
	actual := in
	actual.Options = json.RawMessage(`{"listen":"::","listen_port":443,"tls":{"enabled":true,"reality":{"enabled":true}}}`)
	settings := nodewebsite.Settings{Domain: "node.example.com", CertificatePath: "managed:primary", KeyPath: "managed:primary", PublicPort: 443, Shared: []string{serverTag(node.Id, in.Id)}}
	config, err := json.Marshal(map[string]any{nodewebsite.ConfigKey: settings})
	requireNodeTestSuccess(t, err)
	snapshot := Snapshot{Node: Publication{Id: node.Id, Enable: true}, SettingsVersion: 4, TemplateVersion: 2, Inbounds: []model.NodeInbound{actual}, Deployment: structureSnapshot{Revision: 7, Config: config}}
	node.Website, node.AgentRunning = true, true
	node.SettingsVersion, node.TemplateTargetVersion, node.DesiredRevision, node.AppliedRevision = 4, 2, 7, 7
	node.AppliedSnapshot, err = json.Marshal(snapshot)
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, db.Save(&node).Error)
	before := node
	for i := 0; i < 2; i++ {
		plan, err := ReadWebsitePlan(node.Id)
		requireNodeTestSuccess(t, err)
		if !plan.Applied || plan.Pending || plan.PublicPort != 443 || len(plan.Connections) != 1 {
			t.Fatal("confirmed socket plan lost its deployment proof", plan)
		}
		row := plan.Connections[0]
		if row.Port != 443 || row.OriginalPort != 8443 || !row.Masked || !row.Shared || row.Reason != "shared" {
			t.Fatal("public projection was confused with saved source ports", row)
		}
	}
	requireNodeTestSuccess(t, db.First(&node, node.Id).Error)
	if !reflect.DeepEqual(before, node) {
		t.Fatal("reading the socket plan changed node state")
	}
	var count int64
	requireNodeTestSuccess(t, db.Model(&model.NodePortReservation{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("plan read allocated sockets")
	}
}

func TestWebsitePlanDoesNotClaimMaskingBeforeWebsiteIsApplied(t *testing.T) {
	db, node, _ := fixture(t)
	var in model.NodeInbound
	requireNodeTestSuccess(t, db.First(&in, 1).Error)
	snapshot := Snapshot{Node: Publication{Id: node.Id, Enable: true}, Inbounds: []model.NodeInbound{in}, Deployment: structureSnapshot{Revision: 3, Config: json.RawMessage(`{"inbounds":[]}`)}}
	node.AppliedSnapshot, _ = json.Marshal(snapshot)
	node.Website, node.AgentRunning = true, true
	node.AppliedRevision, node.DesiredRevision, node.SettingsVersion = 3, 3, 1
	requireNodeTestSuccess(t, db.Save(&node).Error)
	plan, err := ReadWebsitePlan(node.Id)
	requireNodeTestSuccess(t, err)
	if !plan.Pending || plan.Applied || plan.Connections[0].Masked || plan.Connections[0].Shared || plan.Connections[0].Reason != "pending" {
		t.Fatal("an unapplied Website toggle was reported as working", plan)
	}
}

func TestWebsitePlanReportsProjectedRootGETAsShared(t *testing.T) {
	node := model.Node{Id: 7}
	original := model.NodeInbound{Id: 11, Type: "vless", Enable: true,
		Options: json.RawMessage(`{"listen":"::","listen_port":8443,"tls":{"enabled":true},"transport":{"type":"http","path":"/","method":"GET"}}`)}
	actual := original
	actual.Options = json.RawMessage(`{"listen":"::","listen_port":443,"tls":{"enabled":true},"transport":{"type":"http","path":"/shared","method":"GET"}}`)
	row := websiteConnectionPlan(node, original, actual, map[string]bool{serverTag(node.Id, original.Id): true}, true)
	if !row.Masked || !row.Shared || row.Reason != "shared" || row.Port != 443 {
		t.Fatal("confirmed distinct GET route was reported as unsupported", row)
	}
}
