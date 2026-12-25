package service

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"gorm.io/gorm"
)

func groupClient(name, group string, selected []uint) map[string]any {
	return map[string]any{"name": name, "group": group, "enable": true, "config": map[string]any{},
		"inbounds": []uint{21}, "nodes": selected, "links": []any{}}
}

func requireClientNodeSources(t *testing.T, id, all, direct, inherited string) model.Client {
	t.Helper()
	clients, err := (&ClientService{}).Get(id)
	requireNodeTestSuccess(t, err)
	client := (*clients)[0]
	if string(client.Nodes) != all || string(client.DirectNodes) != direct || string(client.GroupNodes) != inherited {
		t.Fatalf("unexpected node sources: total=%s direct=%s group=%s", client.Nodes, client.DirectNodes, client.GroupNodes)
	}
	return client
}

func groupAssignmentDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := wholeNodeDB(t)
	requireNodeTestSuccess(t, db.Model(&model.Node{}).Where("id = ?", 2).Updates(map[string]any{
		"assignment_mode": model.NodeAssignmentWhole, "agent_protocol": 2, "template_target_version": 1,
	}).Error)
	return db
}

func TestGroupNodesCoverExistingFutureAndMovedClients(t *testing.T) {
	db := groupAssignmentDB(t)
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", groupClient("first", "alpha", []uint{2})))
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", groupClient("second", "alpha", []uint{1})))
	before := requireClientNodeSources(t, "1", "[2]", "[2]", "[]")
	requireNodeTestSuccess(t, nodes.SaveNodeGroups(nodes.NodeGroupsRequest{NodeID: 1, Groups: []string{"alpha"}}, "fixture"))
	after := requireClientNodeSources(t, "1", "[1,2]", "[2]", "[1]")
	if !reflect.DeepEqual(before.Config, after.Config) {
		t.Fatal("assigning a group replaced existing credentials")
	}
	requireClientNodeSources(t, "2", "[1]", "[1]", "[1]")
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", groupClient("future", "alpha", []uint{})))
	requireClientNodeSources(t, "3", "[1]", "[]", "[1]")
	after.Group = "beta"
	after.NodeInbounds = nil
	requireNodeTestSuccess(t, saveWholeClient(t, db, "edit", after))
	requireClientNodeSources(t, "1", "[2]", "[2]", "[]")
	requireNodeTestSuccess(t, nodes.SaveNodeGroups(nodes.NodeGroupsRequest{NodeID: 1, ExpectedRevision: 1, Groups: []string{}}, "fixture"))
	requireClientNodeSources(t, "2", "[1]", "[1]", "[]")
	requireClientNodeSources(t, "3", "[]", "[]", "[]")
	var grant model.ClientNode
	requireNodeTestSuccess(t, db.First(&grant, "client_id = ? AND node_id = ?", 3, 1).Error)
	if grant.Active || grant.Generation < 2 {
		t.Fatal("group removal did not retain the revocation fence")
	}
}

func TestGroupNodeCountsAndUnchangedPolicyDoNotWrite(t *testing.T) {
	db := groupAssignmentDB(t)
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", groupClient("both", "alpha", []uint{1})))
	request := nodes.NodeGroupsRequest{NodeID: 1, Groups: []string{"alpha", "future-group"}}
	requireNodeTestSuccess(t, nodes.SaveNodeGroups(request, "fixture"))
	bundle, err := nodes.Bundle()
	requireNodeTestSuccess(t, err)
	node := bundle["nodes"].([]model.Node)[0]
	if node.Usage.Clients != 1 || node.Usage.Groups != 2 {
		t.Fatal("usage duplicated a manual/group client or omitted an empty group")
	}
	var writes int
	count := func(_ *gorm.DB) { writes++ }
	requireNodeTestSuccess(t, db.Callback().Update().Before("gorm:update").Register("group_unchanged", count))
	requireNodeTestSuccess(t, db.Callback().Create().Before("gorm:create").Register("group_unchanged", count))
	t.Cleanup(func() {
		db.Callback().Update().Remove("group_unchanged")
		db.Callback().Create().Remove("group_unchanged")
	})
	request.ExpectedRevision = 1
	requireNodeTestSuccess(t, nodes.SaveNodeGroups(request, "fixture"))
	_, err = nodes.Bundle()
	requireNodeTestSuccess(t, err)
	if writes != 0 {
		t.Fatal("unchanged group save or usage polling wrote database state")
	}
	request.ExpectedRevision = 0
	if nodes.SaveNodeGroups(request, "fixture") == nil {
		t.Fatal("stale group update was accepted")
	}
}

func TestOriginalNodesFieldStillEditsAnEchoedSourceProjection(t *testing.T) {
	db := groupAssignmentDB(t)
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", groupClient("original-api", "alpha", []uint{1})))
	client := requireClientNodeSources(t, "1", "[1]", "[1]", "[]")
	client.Nodes, client.NodeInbounds = json.RawMessage(`[]`), nil
	requireNodeTestSuccess(t, saveWholeClient(t, db, "edit", client))
	requireClientNodeSources(t, "1", "[]", "[]", "[]")
}

func TestOriginalNodesFieldPinsManualSelectionOnCreate(t *testing.T) {
	db := groupAssignmentDB(t)
	requireNodeTestSuccess(t, nodes.SaveNodeGroups(nodes.NodeGroupsRequest{NodeID: 1, Groups: []string{"alpha"}}, "fixture"))
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", groupClient("manual-and-group", "alpha", []uint{1})))
	client := requireClientNodeSources(t, "1", "[1]", "[1]", "[1]")
	client.Group, client.NodeInbounds = "beta", nil
	requireNodeTestSuccess(t, saveWholeClient(t, db, "edit", client))
	requireClientNodeSources(t, "1", "[1]", "[1]", "[]")
}

func TestWarpOnlyGroupModePreservesAccessAndLegacyEdits(t *testing.T) {
	db := groupAssignmentDB(t)
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", groupClient("both", "alpha", []uint{1})))
	request := nodes.NodeGroupsRequest{NodeID: 1, Groups: []string{"alpha", "beta"}}
	requireNodeTestSuccess(t, nodes.SaveNodeGroups(request, "fixture"))
	before := requireClientNodeSources(t, "1", "[1]", "[1]", "[1]")
	var grantBefore, grantAfter model.ClientNode
	requireNodeTestSuccess(t, db.First(&grantBefore, "client_id = ? AND node_id = ?", 1, 1).Error)
	var taskCount, afterCount int64
	requireNodeTestSuccess(t, db.Model(&model.NodeTask{}).Count(&taskCount).Error)
	request.ExpectedRevision, request.WarpOnlyGroups = 1, []string{"alpha"}
	requireNodeTestSuccess(t, nodes.SaveNodeGroups(request, "fixture"))
	after := requireClientNodeSources(t, "1", "[1]", "[1]", "[1]")
	requireNodeTestSuccess(t, db.First(&grantAfter, "client_id = ? AND node_id = ?", 1, 1).Error)
	requireNodeTestSuccess(t, db.Model(&model.NodeTask{}).Count(&afterCount).Error)
	if !reflect.DeepEqual(before.Config, after.Config) || !reflect.DeepEqual(grantBefore, grantAfter) ||
		before.NodeAssignmentRevision != after.NodeAssignmentRevision || taskCount != afterCount {
		t.Fatal("publication-only mode changed node access")
	}
	request.ExpectedRevision, request.WarpOnlyGroups = 2, nil
	requireNodeTestSuccess(t, nodes.SaveNodeGroups(request, "legacy"))
	bundle, err := nodes.Bundle()
	requireNodeTestSuccess(t, err)
	node := bundle["nodes"].([]model.Node)[0]
	if node.GroupRevision != 2 || !reflect.DeepEqual(node.WarpOnlyGroups, []string{"alpha"}) {
		t.Fatal("legacy edit changed mode or revision")
	}
	for _, invalid := range [][]string{{"missing"}, {"alpha", "alpha"}, {""}} {
		request.WarpOnlyGroups = invalid
		if nodes.SaveNodeGroups(request, "fixture") == nil {
			t.Fatal("invalid publication policy was accepted")
		}
	}
	request.WarpOnlyGroups = []string{}
	requireNodeTestSuccess(t, nodes.SaveNodeGroups(request, "fixture"))
	bundle, err = nodes.Bundle()
	requireNodeTestSuccess(t, err)
	node = bundle["nodes"].([]model.Node)[0]
	if node.GroupRevision != 3 || len(node.WarpOnlyGroups) != 0 {
		t.Fatal("explicit reset did not clear mode")
	}
}
