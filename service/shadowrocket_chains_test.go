package service

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
)

const srBoundLocal = `[{"profile_id":1,"inbound_id":1}]`

func TestShadowrocketChainSettingsLifecycle(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	requireNodeTestSuccess(t, warp.SaveProfile(db, warp.Profile{Tag: "profile", Options: warp.Defaults()}))
	saveInbound(t, &s.InboundService, "new", `{"tag":"original","type":"vless","listen":"127.0.0.1","listen_port":1080}`)
	const key = warp.ShadowrocketChainSetting
	assertSettings := func(want string) string {
		t.Helper()
		all, err := s.SettingService.GetAllSetting()
		requireNodeTestSuccess(t, err)
		if (*all)[key] != want {
			t.Fatalf("expected %s, got %s", want, (*all)[key])
		}
		stamp := SettingsBase(*all)[key]
		if stamp == "" {
			t.Fatal("missing chain field stamp")
		}
		base, err := json.Marshal(map[string]string{key: stamp})
		requireNodeTestSuccess(t, err)
		return string(base)
	}
	save := func(value, base string) error {
		body, err := json.Marshal(map[string]string{key: value})
		requireNodeTestSuccess(t, err)
		_, err = s.SaveEditorSettings(body, base, "test", "localhost")
		return err
	}
	old := assertSettings("[]")
	requireNodeTestSuccess(t, save(`[ { "inbound_id": 1, "profile_id": 1 } ]`, old))
	current := assertSettings(srBoundLocal)
	if err := save("[]", old); !errors.Is(err, ErrSettingsChanged) {
		t.Fatal("stale edit accepted", err)
	}
	requireNodeTestSuccess(t, s.SettingService.Save(db, []byte(`{"subUpdates":"20","warpChains":"[]"}`)))
	if err := save(`[{"profile_id":1,"inbound_id":99}]`, current); err == nil {
		t.Fatal("accepted missing destination")
	}
	assertSettings(srBoundLocal)
	saveInbound(t, &s.InboundService, "edit", `{"id":1,"tag":"renamed","type":"vless","listen":"127.0.0.1","listen_port":1080}`)
	assertSettings(srBoundLocal)
	saveInbound(t, &s.InboundService, "edit", `{"id":1,"tag":"renamed","type":"trojan","listen":"127.0.0.1","listen_port":1080,"enable":false}`)
	assertSettings(srBoundLocal)
	if err := s.InboundService.Save(db, "del", []byte(`"renamed"`), "", "localhost"); err == nil || err.Error() != "shadowrocket_chain_in_use" {
		t.Fatal("referenced inbound was not guarded", err)
	}
	requireNodeTestSuccess(t, s.SettingService.ResetSettings())
	assertSettings(srBoundLocal)
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	requireNodeTestSuccess(t, save("[]", current))
	saveInbound(t, &s.InboundService, "del", `"renamed"`)
	requireNodeTestSuccess(t, warp.DeleteProfile(db, 1))
	assertSettings("[]")
}

func TestShadowrocketChainPatchIsAtomic(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, db.Create(&model.Inbound{Id: 1, Type: "vless", Tag: "one"}).Error)
	requireNodeTestSuccess(t, warp.SaveProfile(db, warp.Profile{Tag: "profile", Options: warp.Defaults()}))
	requireNodeTestSuccess(t, warp.SaveChains(db, srBoundLocal))
	for _, patch := range []string{
		`{"subShadowrocketChains":"broken","warpChains":"[]"}`,
		`{"subShadowrocketChains":"null","subShadowrocketChains":"[]"}`,
		`{"subShadowrocketChains":"[]","subShadowrocket\u0043hains":"[]"}`,
	} {
		_, err := s.Save("settings", "set", []byte(patch), "", "test", "localhost", "")
		if err == nil || err.Error() != "shadowrocket_chain_invalid" {
			t.Fatal("invalid chain patch was accepted", err)
		}
	}
	if got, err := warp.ChainSettings(db); err != nil || got != srBoundLocal {
		t.Fatal("failed edit changed Clash settings")
	}
}
