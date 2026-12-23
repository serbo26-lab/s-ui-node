package warp

import (
	"errors"
	"slices"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

const shadowrocketLocal = `[{"profile_id":1,"inbound_id":7}]`
const shadowrocketRemote = `[{"profile_id":1,"node_id":7}]`

func TestShadowrocketChainShape(t *testing.T) {
	for _, raw := range []string{
		"", "null", "{}", "[null]", "[{}]", "[true]", shadowrocketLocal + "[]",
		`[{"Profile_ID":1,"inbound_id":7}]`, `[{"profile_id":1,"inbound_id":"7"}]`,
		`[{"profile_id":0,"inbound_id":1}]`, `[{"profile_id":1,"inbound_id":0}]`,
		`[{"profile_id":null,"inbound_id":2}]`, `[{"profile_id":1,"inbound_id":1,"node_id":null}]`,
		`[{"profile_id":1,"inbound_id":7,"node_id":0}]`, `[{"profile_id":1,"node_id":7,"inbound_id":7}]`,
		`[{"profile_id":1,"node_id":7,"node_id":8}]`, `[{"profile_id":2,"profile_id":1,"inbound_id":7}]`,
		`[{"profile_id":1.1,"inbound_id":7}]`, `[{"profile_id":1,"node_id":-2}]`,
		`[{"profile_id":1,"node_id":7,"unknown":1}]`, `[{"profile_id":1}]`,
		`[{"profile_id":1,"node_id":7},{"profile_id":1,"node_id":7}]`,
		`[{"profile_id":1,"inbound_id":7},{"profile_id":2,"inbound_id":7}]`,
		`[{"profile_id":1,"node_id":7},{"profile_id":2,"node_id":7}]`,
	} {
		if _, err := parseShadowrocketChains(raw); !errors.Is(err, errShadowrocketInvalid) {
			t.Errorf("wrong result for %q: %v", raw, err)
		}
	}
}

func TestShadowrocketNodeEligibility(t *testing.T) {
	db := testStore(t)
	node := model.Node{Id: 7, Enable: true, AgentProtocol: 2, AssignmentMode: model.NodeAssignmentWhole, TemplateTargetVersion: 1}
	entry := model.NodeInbound{NodeId: 7, Tag: "n", Enable: true, Type: "vless"}
	check := func(expected error) {
		t.Helper()
		_, err := ValidateShadowrocketChains(db, shadowrocketRemote)
		if !errors.Is(err, expected) {
			t.Fatalf("expected %v, got %v", expected, err)
		}
	}
	check(errShadowrocketTarget)
	requireOK(t, db.Create(&node).Error)
	check(errShadowrocketTarget)
	requireOK(t, db.Create(&entry).Error)
	check(nil)
	for _, tc := range []struct {
		obj       any
		field     string
		bad, good any
	}{
		{&node, "enable", false, true},
		{&node, "agent_protocol", 1, 2},
		{&node, "template_target_version", 0, 1},
		{&node, "assignment_mode", "", model.NodeAssignmentWhole},
		{&entry, "enable", false, true},
		{&entry, "retired", true, false},
		{&entry, "type", "trojan", "vless"},
	} {
		requireOK(t, db.Model(tc.obj).Update(tc.field, tc.bad).Error)
		check(errShadowrocketTarget)
		requireOK(t, db.Model(tc.obj).Update(tc.field, tc.good).Error)
		check(nil)
	}
	requireOK(t, db.Create(&model.Inbound{Id: 7, Tag: "local", Type: "vless", Enable: true}).Error)
	const both = `[{"profile_id":1,"inbound_id":7},{"profile_id":1,"node_id":7}]`
	got, err := ValidateShadowrocketChains(db, both)
	requireOK(t, err)
	if got != both {
		t.Fatal("overlapping IDs from separate sources changed")
	}
}

func TestShadowrocketProfileAndLocalEligibility(t *testing.T) {
	db := testStore(t)
	check := func(expected error) {
		t.Helper()
		_, err := ValidateShadowrocketChains(db, shadowrocketLocal)
		if !errors.Is(err, expected) {
			t.Fatalf("expected %v, got %v", expected, err)
		}
	}
	check(errShadowrocketTarget)
	in := model.Inbound{Id: 7, Tag: "local", Type: "trojan", Enable: true}
	requireOK(t, db.Create(&in).Error)
	check(errShadowrocketTarget)
	requireOK(t, db.Model(&in).Updates(map[string]any{"type": "vless", "enable": false}).Error)
	check(errShadowrocketTarget)
	requireOK(t, db.Model(&in).Update("enable", true).Error)
	check(nil)
	opt := Defaults()
	opt.UDP = false
	requireOK(t, SaveProfile(db, Profile{ID: 1, Tag: "renamed", Options: opt}))
	check(errShadowrocketProfile)
	opt.UDP = true
	opt.Initial, opt.Noise, opt.Timings, opt.Extensions = false, false, false, false
	requireOK(t, SaveProfile(db, Profile{ID: 1, Tag: "renamed", Options: opt}))
	check(errShadowrocketProfile)
	requireOK(t, DeleteProfile(db, 1))
	check(errShadowrocketProfile)
}

func TestShadowrocketPersistedPolicy(t *testing.T) {
	db := testStore(t)
	requireOK(t, db.Create(&model.Inbound{Id: 7, Type: "vless", Tag: "subject"}).Error)
	requireOK(t, SaveChains(db, `[{"profile_id":2,"inbound_id":7}]`))
	if rows, err := ShadowrocketChains(db); err != nil || len(rows) != 0 {
		t.Fatal("Clash changed the default", err)
	}
	setting := model.Setting{Key: ShadowrocketChainSetting, Value: shadowrocketLocal}
	requireOK(t, db.Create(&setting).Error)
	requireOK(t, SetIPLimitMode(db, false))
	c := assigned(t, db, 1)
	if drain(t, db, 0) != 1 {
		t.Fatal("synthetic tunnel missing")
	}
	requireOK(t, SaveProfile(db, Profile{ID: 1, Tag: "updated", Options: Defaults()}))
	if err := DeleteProfile(db, 1); !errors.Is(err, errShadowrocketInUse) {
		t.Fatal("removed a referenced profile", err)
	}
	tunnels, err := Subscription(db, c)
	requireOK(t, err)
	if len(tunnels) != 1 || tunnels[0].ProfileID != 1 || tunnels[0].Name != "updated #1" || len(tunnels[0].Inbounds) > 0 {
		t.Fatal("renaming lost profile identity or mixed the two policies")
	}
	if got, err := ChainSettings(db); err != nil || got != `[{"profile_id":2,"inbound_id":7}]` {
		t.Fatal("Clash changed", err)
	}
	// Simulate inconsistent data restored outside the ordinary delete path.
	requireOK(t, db.Delete(&model.WarpProfile{}, 1).Error)
	rows, err := ShadowrocketChains(db)
	requireOK(t, err)
	if !slices.Equal(rows, []ShadowrocketTarget{{ProfileID: 1, InboundID: 7}}) {
		t.Fatal("lost mandatory reference")
	}
	requireOK(t, db.Model(&setting).Update("value", "null").Error)
	if _, err := ShadowrocketChains(db); !errors.Is(err, errShadowrocketInvalid) {
		t.Fatal("ignored malformed stored policy")
	}
	requireOK(t, db.Model(&setting).Update("value", shadowrocketLocal).Error)
	requireOK(t, db.Create(&model.Setting{Key: ShadowrocketChainSetting, Value: "[]"}).Error)
	if _, err := ShadowrocketChains(db); !errors.Is(err, errShadowrocketInvalid) {
		t.Fatal("picked a duplicate policy")
	}
}
