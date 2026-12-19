package service

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
)

const settingsAge = "sessionMaxAge"

func TestSettingsEditorRejectsIncompleteGuards(t *testing.T) {
	s := lifecycleService(t)
	patch := []byte(`{"sessionMaxAge":"37"}`)
	for _, base := range []string{"", "null", "{}", "{", `{"webPort":"x"}`, `{"sessionMaxAge":"x","webPort":"x"}`} {
		if _, err := s.SaveEditorSettings(patch, base, "test", "localhost"); !errors.Is(err, ErrSettingsChanged) {
			t.Error("accepted a missing or invalid stamp")
		}
	}
	for _, key := range []string{"secret", "version", "config", "maintenance", "unknown"} {
		fields := map[string]string{key: "x"}
		if len(SettingsBase(fields)) != 0 {
			t.Errorf("stamped private key %s", key)
		}
		raw, _ := json.Marshal(fields)
		if _, err := s.SaveEditorSettings(raw, string(raw), "test", "localhost"); !errors.Is(err, ErrSettingsChanged) {
			t.Error("accepted a non-editor key")
		}
	}
}

func TestSettingsEditorConcurrentFirstSave(t *testing.T) {
	s := lifecycleService(t)
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	base, _ := json.Marshal(SettingsBase(map[string]string{settingsAge: defaultValueMap[settingsAge]}))
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, change := range []string{`{"sessionMaxAge":"41"}`, `{"sessionMaxAge":"42"}`} {
		go func() {
			<-start
			_, err := s.SaveEditorSettings([]byte(change), string(base), "test", "localhost")
			done <- err
		}()
	}
	close(start)
	a, b := <-done, <-done
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, ErrSettingsChanged) || b != nil {
		t.Fatalf("wanted one winner and one conflict, got %v and %v", a, b)
	}
	if len(s.GetChanges("test", "settings", "10")) != 1 {
		t.Fatal("only the winning edit should be in the history")
	}
}

func TestSettingsEditorChecksStoredChainsBeforeWriting(t *testing.T) {
	s := lifecycleService(t)
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	base, _ := json.Marshal(SettingsBase(map[string]string{warp.ChainSetting: "[]"}))
	save := func() error {
		_, err := s.SaveEditorSettings([]byte(`{"warpChains":"[]"}`), string(base), "test", "localhost")
		return err
	}
	if err := save(); err != nil {
		t.Fatal(err)
	}
	db := database.GetDB()
	if err := db.Create(&model.WarpChain{ProfileID: 1, NodeID: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := save(); !errors.Is(err, ErrSettingsChanged) {
		t.Fatal("stale chain edit was not refused")
	}
	if stored, err := warp.ChainSettings(db); err != nil || stored == "[]" {
		t.Fatal("a stale edit deleted a chain")
	}
}
