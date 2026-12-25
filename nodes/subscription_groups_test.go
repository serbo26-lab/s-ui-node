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
