package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func countChanges(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := database.GetDB().Model(model.Changes{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// With changesLog off, a settings save -- the one turning it off included --
// leaves no entry, and turning it back on is itself recorded.
func TestChangesLogSwitch(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	save := func(v string) {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{"changesLog": v})
		if _, err := s.Save("settings", "set", payload, "", "admin", "localhost", ""); err != nil {
			t.Fatal(err)
		}
	}

	save("false")
	if n := countChanges(t); n != 0 {
		t.Fatalf("turning the log off was recorded: %d entries", n)
	}
	if err := recordChanges(db, model.Changes{Actor: "DepleteJob", Key: "clients", Action: "disable"}); err != nil {
		t.Fatal(err)
	}
	if n := countChanges(t); n != 0 {
		t.Fatalf("an entry was written with the log off: %d", n)
	}

	save("true")
	if n := countChanges(t); n != 1 {
		t.Fatalf("turning the log on was not recorded: %d entries", n)
	}
}

func TestSaveRejectsInvalidChangesSettings(t *testing.T) {
	db := settingTestDB(t)
	s := &SettingService{}
	for k, v := range map[string]string{"changesLog": "maybe", "changesAge": "-1"} {
		payload, _ := json.Marshal(map[string]string{k: v})
		if err := s.Save(db, payload); err == nil {
			t.Errorf("Save accepted %s=%q", k, v)
		}
	}
	for k, v := range map[string]string{"changesLog": "false", "changesAge": "0"} {
		payload, _ := json.Marshal(map[string]string{k: v})
		if err := s.Save(db, payload); err != nil {
			t.Errorf("Save rejected %s=%q: %v", k, v, err)
		}
	}
}

func TestDelOldAndAllChanges(t *testing.T) {
	db := clientTestDB(t)
	s := &ConfigService{}
	now := time.Now().Unix()
	for _, dt := range []int64{now - 10*86400, now - 2*86400, now} {
		if err := db.Create(&model.Changes{DateTime: dt, Actor: "admin", Key: "clients", Action: "edit"}).Error; err != nil {
			t.Fatal(err)
		}
	}

	// An explicit 0 disables age pruning, not the independent row budget.
	if err := s.SettingService.setInt("changesAge", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DelOldChanges(); err != nil {
		t.Fatal(err)
	}
	if n := countChanges(t); n != 3 {
		t.Fatalf("changesAge 0 deleted entries: %d left", n)
	}

	if err := s.SettingService.setInt("changesAge", 5); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DelOldChanges(); err != nil {
		t.Fatal(err)
	}
	if n := countChanges(t); n != 2 {
		t.Fatalf("changesAge 5 left %d entries, want 2", n)
	}

	if err := s.DelChanges(); err != nil {
		t.Fatal(err)
	}
	if n := countChanges(t); n != 0 {
		t.Fatalf("DelChanges left %d entries", n)
	}
}

func TestChangesRowBudgetKeepsNewest(t *testing.T) {
	db := clientTestDB(t)
	for i := 1; i <= 6; i++ {
		if err := db.Create(&model.Changes{DateTime: int64(i), Actor: "fixture", Key: "clients"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := capChanges(db, 3); err != nil {
		t.Fatal(err)
	}
	var rows []model.Changes
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].DateTime != 4 || rows[2].DateTime != 6 {
		t.Fatalf("unexpected retained journal: %v", rows)
	}
	if err := capChanges(db, 10); err != nil || countChanges(t) != 3 {
		t.Fatal("budget removed entries below limit", err)
	}
}
