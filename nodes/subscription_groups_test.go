package nodes

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestSubscriptionGroupOverlapAndWithdrawal(t *testing.T) {
	db, node, client := fixture(t)
	confirm(t, db, node)
	client.Group = "lab"
	requireNodeTestSuccess(t, db.Create(&model.NodeGroup{NodeId: node.Id, Group: client.Group}).Error)
	check := func(direct string, count int) {
		t.Helper()
		client.DirectNodes = json.RawMessage(direct)
		requireNodeTestSuccess(t, SaveClientAssignments(db, &client))
		items, err := ClientInbounds(db, client)
		if err != nil || len(items) != count {
			t.Fatalf("expected %d confirmed connections, got %d: %v", count, len(items), err)
		}
	}
	check("[1]", 1)
	check("[]", 1)
	client.Group = "another"
	check("[]", 0)
	// A previous confirmation cannot be reused after a grant was withdrawn.
	client.Group = "lab"
	check("[]", 0)
}

func TestConfirmedSubscriptionRequiresAppliedGrant(t *testing.T) {
	db, node, client := fixture(t)
	client.Group = "restricted"
	requireNodeTestSuccess(t, db.Create(&model.NodeGroup{NodeId: node.Id, Group: client.Group, WarpOnly: true}).Error)
	check := func(want int) {
		t.Helper()
		sub, err := NewConfirmedSubscription(db, client)
		requireNodeTestSuccess(t, err)
		if !sub.WarpOnly[node.Id] || len(sub.Inbounds) != want {
			t.Fatalf("want restricted mode and %d confirmed inputs", want)
		}
		for _, in := range sub.Inbounds {
			if in.SourceNodeID != node.Id {
				t.Fatal("lost node identity")
			}
		}
	}
	check(0)
	confirm(t, db, node)
	check(1)
	requireNodeTestSuccess(t, db.Model(&model.ClientNode{}).Where("client_id = ? AND node_id = ?", client.Id, node.Id).Update("active", false).Error)
	check(0)
}

func TestConfirmedSubscriptionRequiresGroupPolicy(t *testing.T) {
	db, node, client := fixture(t)
	confirm(t, db, node)
	client.Group = "pilot"
	requireNodeTestSuccess(t, db.Migrator().RenameTable(&model.NodeGroup{}, "unavailable_groups"))

	if sub, err := NewConfirmedSubscription(db, client); err == nil || sub != nil {
		t.Fatal("grouped subscription bypassed missing policy")
	}
	if _, err := StrictWarpOnlyNodeIDs(db, client.Group); err == nil {
		t.Fatal("missing policy passed the final publication check")
	}

	// Preserve existing projections for older databases.
	clash, err := NewClashSubscription(db, client)
	requireNodeTestSuccess(t, err)
	links, modes, err := ClientInboundsWithPolicy(db, client)
	requireNodeTestSuccess(t, err)
	native, err := NewNativeSubscription(db, client)
	requireNodeTestSuccess(t, err)
	if len(clash.Inbounds) != 1 || len(links) != 1 || len(native.Inbounds) != 1 || len(modes) != 0 {
		t.Fatal("legacy projections changed")
	}

	client.Group = ""
	sub, err := NewConfirmedSubscription(db, client)
	requireNodeTestSuccess(t, err)
	if len(sub.Inbounds) != 1 || len(sub.WarpOnly) != 0 {
		t.Fatal("ungrouped client lost an independent grant")
	}
}
