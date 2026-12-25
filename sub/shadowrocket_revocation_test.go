package sub

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/warp"
	"gorm.io/gorm"
)

// A client may retain the last successful download. Verify current publication
// through the same URLs without assuming anything about a device cache.
func TestShadowrocketAccessTransitions(t *testing.T) {
	c, handler := srAssignedClient(t)
	db := database.GetDB()
	in := model.Inbound{Id: 1, Type: "vless", Enable: true, Tag: "demo", Addrs: json.RawMessage("[]"), OutJson: json.RawMessage(srDependencyRecord(false, "local", ""))}
	srTestOK(t, db.Create(&in).Error)
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	info := ShadowrocketPreview(c.Id)
	srExpectList(t, handler, info.Servers, 200, "local.invalid")
	rules := srRead(t, handler, info.Rules)
	for _, change := range []map[string]any{
		{"enable": false}, {"expiry": time.Now().Unix()}, {"volume": 100, "up": 40, "down": 60},
	} {
		srTestOK(t, db.Model(&c).Updates(change).Error)
		srAssertDenied(t, handler, info)
		if ShadowrocketPreview(c.Id).Problem != "access" {
			t.Error("preview available while access was revoked")
		}
		srTestOK(t, db.Model(&c).Updates(map[string]any{"enable": true, "expiry": 0, "volume": 0, "up": 0, "down": 0}).Error)
		srExpectList(t, handler, info.Servers, 200, "local.invalid")
	}
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[]")).Error)
	srExpectList(t, handler, info.Servers, 200)
	if srRead(t, handler, info.Rules) != rules {
		t.Fatal("withdrawal changed the rules")
	}
	srAssignLinks(t, c, Link{Type: "external", Uri: srTestHY2})
	srExpectList(t, handler, info.Servers, 200, "hy.invalid")
}

func TestShadowrocketGroupWithdrawalDuringRender(t *testing.T) {
	for _, tc := range []struct {
		name, direct string
		remaining    []string
	}{
		{"keep-manual", "[2]", []string{"node2.invalid"}},
		{"last-node", "[]", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, handler := srAssignedClient(t)
			db := database.GetDB()
			// Pre-fill credentials so group edits don't rotate the entire client.
			c.Group = "pilot"
			srTestOK(t, nodes.EnsureLocalCredentials(&c, nodeagent.InboundTypes(true)))
			srTestOK(t, db.Save(&c).Error)
			srChainNode(t, c, 1)
			if len(tc.remaining) > 0 {
				srChainNode(t, c, 2)
			}
			srTestOK(t, db.Create(&model.NodeGroup{NodeId: 1, Group: c.Group}).Error)
			c.DirectNodes = json.RawMessage(tc.direct)
			srTestOK(t, nodes.SaveClientAssignments(db, &c))
			url := ShadowrocketPreview(c.Id).Servers
			srExpectList(t, handler, url, 200, append([]string{"node1.invalid"}, tc.remaining...)...)

			// Commit the withdrawal after reading nodes but before the final check.
			changed := false
			srTestOK(t, db.Callback().Query().After("gorm:query").Register("sr_test_withdraw_group", func(tx *gorm.DB) {
				if changed || tx.Statement.Table != "warp_assignments" {
					return
				}
				changed = true
				srTestOK(t, nodes.SaveNodeGroups(nodes.NodeGroupsRequest{NodeID: 1, Groups: []string{}}, "fixture"))
			}))
			res := srRequest(handler, "GET", url)
			if !changed {
				t.Fatal("group edit did not run")
			}
			var current model.Client
			srTestOK(t, db.First(&current, c.Id).Error)
			if len(tc.remaining) > 0 && (current.NodeGeneration != c.NodeGeneration || current.NodeAssignmentRevision == c.NodeAssignmentRevision) {
				t.Fatal("expected only the assignment revision to change")
			}
			if res.Code != 400 || res.Body.String() != "Error!" {
				t.Errorf("in-flight GET returned HTTP %d, want 400 without a list", res.Code)
			}
			srExpectList(t, handler, url, 200, tc.remaining...)
		})
	}
}

func TestShadowrocketWarpPendingRemoval(t *testing.T) {
	c, handler := srAssignedClient(t)
	db := database.GetDB()
	opts, err := json.Marshal(warp.Defaults())
	srTestOK(t, err)
	data, _ := srSyntheticCredentials(t, 1)
	srTestOK(t, db.Create(&model.WarpProfile{ID: 1, Tag: "test", Options: opts}).Error)
	assignment := model.WarpAssignment{ClientID: c.Id, ProfileID: 1}
	srTestOK(t, db.Create(&assignment).Error)
	srTestOK(t, db.Create(&model.WarpRegistration{ClientID: c.Id, OwnerCreated: c.CreatedAt, ProfileID: 1, Number: 1, Data: data}).Error)
	info := ShadowrocketPreview(c.Id)
	srExpectList(t, handler, info.Servers, 200, warp.Defaults().Server)
	state, err := warp.ReadStatus(db, c.Id)
	srTestOK(t, err)
	if len(state.Entries) != 1 || !state.Entries[0].Published {
		t.Fatal("missing initial registration")
	}
	srTestOK(t, warp.QueueRevocation(db, warp.RevokeCommand{Client: c.Id, Profile: 1, Number: 1, Action: "remove", Revision: state.Entries[0].Revision}))
	srExpectList(t, handler, info.Servers, 200)
	srAssignLinks(t, c, Link{Type: "external", Uri: srTestHY2})
	srExpectList(t, handler, info.Servers, 200, "hy.invalid")
	state, err = warp.ReadStatus(db, c.Id)
	srTestOK(t, err)
	if len(state.Entries) != 1 || state.Entries[0].Published || state.Entries[0].Action != "remove" {
		t.Fatal("a subscription read must not complete the pending operation")
	}
}
