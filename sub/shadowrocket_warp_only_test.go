package sub

import (
	"encoding/json"
	"net/http"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"gorm.io/gorm"
)

func TestShadowrocketConditionalNodeBinding(t *testing.T) {
	a, e := srAssignedClient(t)
	b := srSeed(t, "ordinary")
	db := database.GetDB()
	srChainLocal(t, 1, "local")
	srPublishMixedNode(t, &a, &b)
	srTestOK(t, db.Model(&a).Update("group", "limited").Error)
	srTestOK(t, db.Model(&b).Update("group", "ordinary").Error)
	srTestOK(t, db.Create(&[]model.NodeGroup{{NodeId: 1, Group: "limited", WarpOnly: true}, {NodeId: 1, Group: "ordinary"}}).Error)
	srAssignedProfile(t, a, 1)
	srTestOK(t, warp.SaveChains(db, srNodeOnly))
	first, second := ShadowrocketPreview(a.Id), ShadowrocketPreview(b.Id)
	ordinary := srRead(t, e, second.Servers)
	control := srOtherFormats(t, a)
	// Clash has its own assignment. No automatic SR chain or direct copy.
	srExpectList(t, e, first.Servers, 200, "local.invalid", warp.Defaults().Server)
	srSave(t, map[string]string{warp.ShadowrocketWarpOnlyChainSetting: srNodeOnly})
	if srRead(t, e, second.Servers) != ordinary || srOtherFormats(t, a) != control {
		t.Fatal("conditional assignment changed an ordinary client or another format")
	}
	if got := ShadowrocketPreview(a.Id); got.Count != 3 || got.Servers != first.Servers || got.Rules != first.Rules {
		t.Fatal("preview disagrees with subscription")
	}
	rows := srChainRows(t, e, first.Servers, 3)
	srCheckChain(t, rows[1], rows[2])
	if rows[0]["server"] != "local.invalid" || rows[1]["port"] != 14443 {
		t.Fatal("incompatible input escaped node restriction")
	}
	// The pre-existing global binding must remain mandatory in both groups.
	srSave(t, map[string]string{warp.ShadowrocketWarpOnlyChainSetting: "[]", warp.ShadowrocketChainSetting: srNodeOnly})
	srExpectList(t, e, second.Servers, 200, "local.invalid")
	rows = srChainRows(t, e, first.Servers, 3)
	srCheckChain(t, rows[1], rows[2])
	srTestOK(t, db.Where("client_id = ?", a.Id).Delete(&model.WarpAssignment{}).Error)
	srExpectList(t, e, first.Servers, 200, "local.invalid")
}

func TestShadowrocketWarpOnlySlotChanges(t *testing.T) {
	t.Run("ip-limit", func(t *testing.T) { srCheckSlotWithdrawal(t, true) })
	t.Run("fixed", func(t *testing.T) { srCheckSlotWithdrawal(t, false) })
}

// Set the policy before seeding the ready assignment. Raising the target on
// an existing assignment queues work, which blocks revocation until settled.
func srCheckSlotWithdrawal(t *testing.T, byIP bool) {
	t.Helper()
	c, e := srIntegratedGroup(t, false)
	db := database.GetDB()
	srEnableWarpOnly(t)
	if byIP {
		srTestOK(t, db.Create(&ipmodel.ClientRule{ClientID: c.Id, CreatedAt: c.CreatedAt, Limit: 2}).Error)
		srTestOK(t, warp.SetIPLimitMode(db, true))
	} else {
		srTestOK(t, warp.SetRegistrationPolicy(db, warp.RegistrationPolicy{FixedCount: 2}))
	}
	srAssignedProfile(t, c, 3)
	srSave(t, map[string]string{warp.ShadowrocketWarpOnlyChainSetting: srNodeOnly})
	path := ShadowrocketPreview(c.Id).Servers
	rows := srChainRows(t, e, path, 4)
	for i := range 2 {
		srCheckChain(t, rows[i], rows[2+i])
	}
	state, err := warp.ReadStatus(db, c.Id)
	srTestOK(t, err)
	srTestOK(t, warp.QueueRevocation(db, warp.RevokeCommand{Client: c.Id, Profile: 1, Number: 1, Action: "remove", Revision: state.Entries[0].Revision}))
	next := srChainRows(t, e, path, 4)
	for i := range 2 {
		srCheckChain(t, next[i], next[2+i])
	}
	if rows[1]["name"] != next[0]["name"] || next[3]["name"] != "Hop #3" {
		t.Fatal("wrong published slots")
	}
	if next[2]["private-key"] != rows[3]["private-key"] || next[3]["private-key"] == rows[2]["private-key"] {
		t.Fatal("unexpected slot replacement after withdrawal")
	}
	srTestOK(t, db.Where("client_id = ?", c.Id).Delete(&model.WarpAssignment{}).Error)
	srExpectList(t, e, path, 400)
}

// TestShadowrocketWarpOnlyFixedSlots covers the fixed-count policy independently
// of IP limits. All three registrations are synthetic and already exist.
func TestShadowrocketWarpOnlyFixedSlots(t *testing.T) {
	c, e := srIntegratedGroup(t, false)
	db := database.GetDB()
	srEnableWarpOnly(t)
	srAssignedProfile(t, c, 3)
	srSave(t, map[string]string{warp.ShadowrocketWarpOnlyChainSetting: srNodeOnly})

	setCount := func(n uint32) {
		t.Helper()
		srTestOK(t, warp.SetRegistrationPolicy(db, warp.RegistrationPolicy{FixedCount: n}))
	}
	setCount(1)
	urls := ShadowrocketPreview(c.Id)
	rules := srRead(t, e, urls.Rules)
	checkPairs := func(n int) []map[string]any {
		t.Helper()
		info := ShadowrocketPreview(c.Id)
		if info.Count != n*2 || info.Servers != urls.Servers || info.Rules != urls.Rules {
			t.Fatal("unexpected preview count or URL change")
		}
		if srRead(t, e, urls.Rules) != rules {
			t.Fatal("changing the registration count changed the rules")
		}
		rows := srChainRows(t, e, urls.Servers, n*2)
		for i := range n {
			srCheckChain(t, rows[i], rows[n+i])
			srCheckWireGuardKeepalive(t, rows[n+i], 25)
		}
		return rows
	}

	one := checkPairs(1)
	first := srRead(t, e, urls.Servers)
	setCount(2)
	two := checkPairs(2)
	second := srRead(t, e, urls.Servers)
	if one[0]["name"] != two[0]["name"] || one[1]["private-key"] != two[2]["private-key"] ||
		two[2]["private-key"] == two[3]["private-key"] {
		t.Fatal("expected a stable first slot and a distinct second slot")
	}

	setCount(1)
	checkPairs(1)
	if srRead(t, e, urls.Servers) != first {
		t.Fatal("one-slot subscription did not round-trip")
	}
	setCount(2)
	checkPairs(2)
	if srRead(t, e, urls.Servers) != second {
		t.Fatal("two-slot subscription did not round-trip")
	}

	srTestOK(t, db.Where("client_id = ?", c.Id).Delete(&model.WarpAssignment{}).Error)
	srExpectList(t, e, urls.Servers, http.StatusBadRequest)
}

func TestShadowrocketConditionalPolicyDuringRender(t *testing.T) {
	for _, edit := range []string{"unbind", "rotate", "add-registration"} {
		t.Run(edit, func(t *testing.T) {
			srCheckConditionalEdit(t, edit)
		})
	}
}

func srCheckConditionalEdit(t *testing.T, edit string) {
	t.Helper()
	c, e := srIntegratedGroup(t, true)
	db := database.GetDB()
	srEnableWarpOnly(t)
	slots := uint(1)
	if edit == "add-registration" {
		slots = 0
	}
	srAssignedProfile(t, c, slots)
	srSave(t, map[string]string{warp.ShadowrocketWarpOnlyChainSetting: srNodeOnly})
	url := ShadowrocketPreview(c.Id).Servers
	data, _ := srSyntheticCredentials(t, 9)
	changed := false
	srTestOK(t, db.Callback().Query().After("gorm:query").Register("sr_visit_profile", func(tx *gorm.DB) {
		if changed || tx.Statement.Table != "warp_profiles" {
			return
		}
		changed = true
		switch edit {
		case "unbind":
			srSave(t, map[string]string{warp.ShadowrocketWarpOnlyChainSetting: "[]"})
		case "rotate":
			srTestOK(t, db.Model(&model.WarpRegistration{}).Where("client_id = ?", c.Id).Update("data", json.RawMessage(data)).Error)
		case "add-registration":
			srTestOK(t, db.Create(&model.WarpRegistration{ClientID: c.Id, OwnerCreated: c.CreatedAt, ProfileID: 1, Number: 1, Data: data}).Error)
		}
	}))
	res := srRequest(e, http.MethodGet, url)
	if !changed || res.Code != 400 || res.Body.String() != "Error!" {
		t.Fatalf("interleaved %v, status %d", changed, res.Code)
	}
}
