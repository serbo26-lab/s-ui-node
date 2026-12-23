package warp

import (
	"errors"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestShadowrocketPreservesUnavailableTargets(t *testing.T) {
	db := testStore(t)
	// A previous binding must remain mandatory while a different one is added.
	requireOK(t, db.Create(&model.Setting{Key: ShadowrocketChainSetting, Value: shadowrocketRemote}).Error)
	requireOK(t, db.Create(&model.Inbound{Id: 7, Tag: "independent", Enable: true, Type: "vless"}).Error)
	const both = `[{"profile_id":1,"node_id":7},{"profile_id":2,"inbound_id":7}]`
	got, err := ValidateShadowrocketChains(db, both)
	if err != nil || got != both {
		t.Errorf("unchanged binding blocked an independent edit: %v", err)
	}
	for _, raw := range []string{`[{"profile_id":2,"node_id":7}]`, `[{"profile_id":1,"node_id":8}]`} {
		if _, err := ValidateShadowrocketChains(db, raw); !errors.Is(err, errShadowrocketTarget) {
			t.Error("allowed a new unavailable target")
		}
	}
	if _, err := ValidateShadowrocketChains(db, "[]"); err != nil {
		t.Error("explicit release blocked", err)
	}
}
