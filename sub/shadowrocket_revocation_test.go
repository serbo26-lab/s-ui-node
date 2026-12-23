package sub

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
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
