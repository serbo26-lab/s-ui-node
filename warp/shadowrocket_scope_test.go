package warp

import (
	"errors"
	"slices"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestShadowrocketStoredScopes(t *testing.T) {
	db := testStore(t)
	nodes, err := ShadowrocketWarpOnlyChains(db)
	requireOK(t, err)
	if len(nodes) != 0 {
		t.Fatal("conditional bindings on upgrade")
	}
	// An inbound and a node can share the same numeric identifier.
	mandatory := model.Setting{Key: ShadowrocketChainSetting, Value: shadowrocketLocal}
	conditional := model.Setting{Key: ShadowrocketWarpOnlyChainSetting, Value: shadowrocketRemote}
	requireOK(t, db.Create(&mandatory).Error)
	requireOK(t, db.Create(&conditional).Error)
	common, restricted, err := ShadowrocketChainBindings(db)
	requireOK(t, err)
	if !slices.Equal(common, []ShadowrocketTarget{{ProfileID: 1, InboundID: 7}}) || !slices.Equal(restricted, []ShadowrocketTarget{{ProfileID: 1, NodeID: 7}}) {
		t.Fatal("mixed scopes")
	}
	requireOK(t, db.Model(&mandatory).Update("value", "[]").Error)
	if err := DeleteProfile(db, 1); !errors.Is(err, errShadowrocketInUse) {
		t.Fatal("deleted conditionally bound profile", err)
	}
	if err := GuardShadowrocketRemoval(db, ShadowrocketTarget{NodeID: 7}); !errors.Is(err, errShadowrocketInUse) {
		t.Fatal("released conditional node", err)
	}
	requireOK(t, GuardShadowrocketRemoval(db, ShadowrocketTarget{InboundID: 7}))
	// Even an unavailable assignment remains protected, but an independent
	// edit can retain it and an operator can deliberately remove it.
	requireOK(t, NormalizeShadowrocketBindings(db, map[string]string{ShadowrocketWarpOnlyChainSetting: shadowrocketRemote}))
	requireOK(t, NormalizeShadowrocketBindings(db, map[string]string{ShadowrocketWarpOnlyChainSetting: "[]"}))
	broken := func() {
		t.Helper()
		if _, _, err := ShadowrocketChainBindings(db); !errors.Is(err, errShadowrocketInvalid) {
			t.Fatal("ambiguous read", err)
		}
		if err := NormalizeShadowrocketBindings(db, map[string]string{ShadowrocketWarpOnlyChainSetting: "[]"}); !errors.Is(err, errShadowrocketInvalid) {
			t.Fatal("ambiguous edit", err)
		}
	}
	requireOK(t, db.Model(&mandatory).Update("value", shadowrocketRemote).Error)
	broken()
	requireOK(t, db.Model(&mandatory).Update("value", "[]").Error)
	for _, v := range []string{"null", shadowrocketLocal, "invalid"} {
		requireOK(t, db.Model(&conditional).Update("value", v).Error)
		broken()
	}
	requireOK(t, db.Model(&conditional).Update("value", shadowrocketRemote).Error)
	requireOK(t, db.Create(&model.Setting{Key: ShadowrocketWarpOnlyChainSetting, Value: "[]"}).Error)
	broken()
}
