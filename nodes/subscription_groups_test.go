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
