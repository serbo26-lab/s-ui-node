package service

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
)

func TestShadowrocketScopeEdits(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	requireNodeTestSuccess(t, warp.SaveProfile(db, warp.Profile{Tag: "scope", Options: warp.Defaults()}))
	node := model.Node{Id: 7, Name: "target", Enable: true, AgentProtocol: 2, AssignmentMode: model.NodeAssignmentWhole, TemplateTargetVersion: 1}
	requireNodeTestSuccess(t, db.Create(&node).Error)
	requireNodeTestSuccess(t, db.Create(&model.NodeInbound{NodeId: 7, Tag: "ws", Type: "vless", Enable: true}).Error)
	const global = warp.ShadowrocketChainSetting
	const restricted = warp.ShadowrocketWarpOnlyChainSetting
	const row = `[{"profile_id":1,"node_id":7}]`
	const empty = "[]"
	assert := func(common, conditional string) {
		t.Helper()
		all, err := s.SettingService.GetAllSetting()
		requireNodeTestSuccess(t, err)
		if (*all)[global] != common || (*all)[restricted] != conditional || SettingsBase(*all)[restricted] != ConfigStamp(conditional) {
			t.Fatal("unexpected settings")
		}
	}
	save := func(changes, expected map[string]string) error {
		t.Helper()
		patch, err := json.Marshal(changes)
		requireNodeTestSuccess(t, err)
		if expected == nil {
			_, err = s.Save("settings", "set", patch, "", "test", "localhost", "")
			return err
		}
		guard, err := json.Marshal(SettingsBase(expected))
		requireNodeTestSuccess(t, err)
		_, err = s.SaveEditorSettings(patch, string(guard), "test", "localhost")
		return err
	}
	assert(empty, empty)
	var count int64
	requireNodeTestSuccess(t, db.Model(&model.Setting{}).Where("key = ?", restricted).Count(&count).Error)
	if count != 0 {
		t.Fatal("a read inserted a conditional policy")
	}
	noPolicy := map[string]string{restricted: empty}
	desired := map[string]string{restricted: row}
	if err := save(desired, nil); !errors.Is(err, ErrSettingsChanged) {
		t.Fatal("unguarded edit", err)
	}
	for _, invalid := range []string{srBoundLocal, `[{"profile_id":1,"node_id":8}]`, `[{"profile_id":2,"node_id":7}]`, "null"} {
		if err := save(map[string]string{restricted: invalid}, noPolicy); err == nil {
			t.Fatal("invalid binding accepted")
		}
	}
	requireNodeTestSuccess(t, save(desired, noPolicy))
	assert(empty, row)
	requireNodeTestSuccess(t, save(map[string]string{"subUpdates": "20"}, nil))
	requireNodeTestSuccess(t, save(desired, nil))
	if err := save(noPolicy, nil); !errors.Is(err, ErrSettingsChanged) {
		t.Fatal("unguarded removal", err)
	}
	if err := save(noPolicy, noPolicy); !errors.Is(err, ErrSettingsChanged) {
		t.Fatal("stale edit", err)
	}
	if err := save(map[string]string{global: row}, map[string]string{global: empty}); err == nil {
		t.Fatal("cross-scope conflict allowed")
	}
	if err := s.SettingService.Save(db, []byte(`{"subShadowrocketWarpOnlyChains":"[]","subShadowrocketWarpOnly\u0043hains":"[]"}`)); err == nil {
		t.Fatal("duplicate setting key")
	}
	assert(empty, row)
	conditional := map[string]string{global: empty, restricted: row}
	common := map[string]string{global: row, restricted: empty}
	requireNodeTestSuccess(t, save(common, conditional))
	assert(row, empty)
	if err := save(desired, noPolicy); err == nil {
		t.Fatal("conditional binding loosened mandatory route")
	}
	requireNodeTestSuccess(t, save(conditional, common))
	requireNodeTestSuccess(t, s.SettingService.ResetSettings())
	assert(empty, row)
}
