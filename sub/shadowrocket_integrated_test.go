package sub

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes"
	"gorm.io/gorm"
)

func srIntegratedGroup(t *testing.T, keepOther bool) (model.Client, http.Handler) {
	t.Helper()
	c, handler := srAssignedClient(t)
	db := database.GetDB()
	c.Group = "pilot"
	srTestOK(t, nodes.EnsureLocalCredentials(&c, nodeagent.InboundTypes(true)))
	srTestOK(t, db.Save(&c).Error)
	srChainNode(t, c, 1)
	c.DirectNodes = json.RawMessage("[]")
	if keepOther {
		srChainNode(t, c, 2)
		c.DirectNodes = json.RawMessage("[2]")
	}
	srTestOK(t, db.Create(&model.NodeGroup{NodeId: 1, Group: c.Group}).Error)
	srTestOK(t, nodes.SaveClientAssignments(db, &c))
	return c, handler
}

func srEnableWarpOnly(t *testing.T) {
	t.Helper()
	srTestOK(t, nodes.SaveNodeGroups(nodes.NodeGroupsRequest{
		NodeID: 1, Groups: []string{"pilot"}, WarpOnlyGroups: []string{"pilot"},
	}, "fixture"))
}

func TestShadowrocketWarpOnlyDoesNotBreakPublication(t *testing.T) {
	for _, tc := range []struct {
		name      string
		keepOther bool
		remaining []string
	}{
		{"remaining-node", true, []string{"node2.invalid"}},
		{"empty-list", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, handler := srIntegratedGroup(t, tc.keepOther)
			info := ShadowrocketPreview(c.Id)
			srExpectList(t, handler, info.Servers, 200, append([]string{"node1.invalid"}, tc.remaining...)...)
			srEnableWarpOnly(t)
			srExpectList(t, handler, info.Servers, 200, tc.remaining...)
			if preview := ShadowrocketPreview(c.Id); preview.Problem != "" || preview.Count != len(tc.remaining) || preview.Rules != info.Rules {
				t.Fatal("WARP-only changed the unrelated list or rules link")
			}
		})
	}
}

func TestShadowrocketWarpOnlyPolicyChangesDuringRender(t *testing.T) {
	c, handler := srIntegratedGroup(t, false)
	db := database.GetDB()
	info := ShadowrocketPreview(c.Id)
	srExpectList(t, handler, info.Servers, 200, "node1.invalid")
	changed := false
	srTestOK(t, db.Callback().Query().After("gorm:query").Register("sr_test_warp_only_policy", func(tx *gorm.DB) {
		if changed || tx.Statement.Table != "warp_assignments" {
			return
		}
		changed = true
		srEnableWarpOnly(t)
	}))
	res := srRequest(handler, http.MethodGet, info.Servers)
	if !changed || res.Code != http.StatusBadRequest || res.Body.String() != "Error!" {
		t.Fatal("stale direct route was not rejected")
	}
	srExpectList(t, handler, info.Servers, 200)
}

func TestShadowrocketRecordsSuccessfulServerDeliveryOnly(t *testing.T) {
	c, handler := srAssignedClient(t)
	db := database.GetDB()
	info := ShadowrocketPreview(c.Id)
	assertFetchCount := func(want int64) {
		t.Helper()
		var count int64
		srTestOK(t, db.Model(&model.SubscriptionFetch{}).Where("client_id = ?", c.Id).Count(&count).Error)
		if count != want {
			t.Fatalf("history count %d, want %d", count, want)
		}
	}
	for _, req := range []struct{ method, address string }{
		{http.MethodHead, info.Servers}, {http.MethodGet, info.Rules}, {http.MethodHead, info.Rules},
		{http.MethodGet, info.Install}, {http.MethodHead, info.Install},
	} {
		if srRequest(handler, req.method, req.address).Code != http.StatusOK {
			t.Fatal("expected successful non-delivery")
		}
	}
	assertFetchCount(0)
	srExpectList(t, handler, info.Servers, 200)
	assertFetchCount(1)
	var record model.SubscriptionFetch
	srTestOK(t, db.Where("client_id = ? AND format = ?", c.Id, model.SubscriptionShadowrocket).First(&record).Error)
	if record.LastFetchedAt <= 0 {
		t.Fatal("successful server GET was not recorded")
	}
	srTestOK(t, db.Model(&record).Update("last_fetched_at", 1).Error)
	srExpectList(t, handler, info.Servers, 200)
	srTestOK(t, db.First(&record).Error)
	if record.LastFetchedAt <= 1 {
		t.Fatal("refresh did not replace the previous timestamp")
	}
	latest := record.LastFetchedAt
	srSave(t, map[string]string{"subShadowrocket": "false"})
	srExpectList(t, handler, info.Servers, 400)
	srTestOK(t, db.First(&record).Error)
	assertFetchCount(1)
	if record.LastFetchedAt != latest {
		t.Fatal("failed GET changed the timestamp")
	}
}
