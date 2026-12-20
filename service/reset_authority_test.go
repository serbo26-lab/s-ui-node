package service

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/alireza0/s-ui/database/model"
)

func TestResetRequiresAutomaticDepletion(t *testing.T) {
	for _, periodic := range []bool{false, true} {
		db := wholeNodeDB(t)
		s := ClientService{}
		now := time.Now().Unix()
		seedResetStates(t, db, now)
		_, err := s.DepleteClients()
		requireNodeTestSuccess(t, err)
		for id := uint(1); id <= 5; id++ {
			if reload(t, db, id).Enable {
				t.Fatalf("unexpected enable before reset %d", id)
			}
		}
		_, err = s.Save(db, "editbulk", []byte(`[{"id":5,"enable":false,"preserveTraffic":true},{"id":3,"remark":"kept","preserveTraffic":true}]`), "example.test")
		requireNodeTestSuccess(t, err)
		before := reload(t, db, 3)
		if periodic {
			_, err = s.ResetClients(db, now+120)
		} else {
			_, err = s.ResetAllClientsTraffic()
		}
		requireNodeTestSuccess(t, err)
		assertResetResults(t, db, periodic, before.NodeGeneration)
		_, err = s.Save(db, "editbulk", []byte(`[{"id":1,"enable":true,"preserveTraffic":true}]`), "example.test")
		requireNodeTestSuccess(t, err)
		if !reload(t, db, 1).Enable {
			t.Error("explicit admin enable ignored")
		}
	}
}

func seedResetStates(t *testing.T, db *gorm.DB, now int64) {
	t.Helper()
	for i, name := range []string{"manual", "manual-at-quota", "exhausted", "expired", "overridden"} {
		requireNodeTestSuccess(t, saveWholeClient(t, db, "new", map[string]any{
			"name": name, "enable": i >= 2, "config": map[string]any{}, "inbounds": []uint{21}, "nodes": []uint{1}, "links": []any{},
		}))
		used := 100
		if i == 0 {
			used = 7
		}
		expires := now + 900
		if name == "expired" {
			expires = now - 1
		}
		requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("name = ?", name).Updates(map[string]any{
			"up": used, "volume": 100, "expiry": expires, "auto_reset": true, "next_reset": now + 100, "reset_days": 1,
		}).Error)
	}
}
func assertResetResults(t *testing.T, db *gorm.DB, periodic bool, generation uint64) {
	t.Helper()
	for id := uint(1); id <= 5; id++ {
		row := reload(t, db, id)
		if row.Enable != (id == 3) || row.Up != 0 || row.TotalUp == 0 {
			t.Errorf("periodic=%v client=%s enabled=%v used=%d totals=%d", periodic, row.Name, row.Enable, row.Up, row.TotalUp)
		}
		if id == 3 && row.NodeGeneration <= generation {
			t.Error("grant generation not advanced")
		}
	}
}
