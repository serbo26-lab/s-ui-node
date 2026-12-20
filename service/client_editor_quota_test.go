package service

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func pausedEditor(t *testing.T) (*ConfigService, int64) {
	t.Helper()
	s := lifecycleService(t)
	db := database.GetDB()
	pool, err := db.DB()
	requireNodeTestSuccess(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	now := time.Now().Unix()
	requireNodeTestSuccess(t, db.Create(&model.Node{Id: 1, Name: "test", Enable: true, AssignmentMode: model.NodeAssignmentWhole, AgentProtocol: 2, TemplateTargetVersion: 1}).Error)
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", map[string]any{
		"name": "cycle", "enable": true, "config": map[string]any{}, "inbounds": []uint{}, "links": []any{}, "direct_nodes": []uint{1},
		"volume": 100, "expiry": now + 900, "autoReset": true, "resetDays": 1, "nextReset": now + 100,
	}))
	requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("id=1").Updates(map[string]any{
		"up": 40, "down": 60, "total_up": 3, "total_down": 7,
	}).Error)
	_, err = s.DepleteClients()
	requireNodeTestSuccess(t, err)
	c := reload(t, db, 1)
	if c.Enable || !c.QuotaPaused || c.HasAccessAt(now) {
		t.Fatal("quota job did not pause the client")
	}
	return s, now
}

func editorCard(t *testing.T, s *ConfigService) (map[string]any, string) {
	t.Helper()
	rows, err := s.EditorClients("1")
	requireNodeTestSuccess(t, err)
	raw, err := json.Marshal(rows[0].Client)
	requireNodeTestSuccess(t, err)
	var data map[string]any
	requireNodeTestSuccess(t, json.Unmarshal(raw, &data))
	for _, key := range []string{"nodeinbounds", "group_nodes", "nodes"} {
		delete(data, key)
	}
	data["preserveTraffic"] = true
	return data, `{"1":"` + rows[0].EditRevision + `"}`
}

func submitCard(t *testing.T, s *ConfigService, data map[string]any, base string) error {
	t.Helper()
	raw, err := json.Marshal(data)
	requireNodeTestSuccess(t, err)
	_, err = s.SaveEditorClients("edit", raw, base, "browser", "example.test")
	return err
}

func accessTaskGeneration(t *testing.T) uint64 {
	t.Helper()
	var task model.NodeTask
	requireNodeTestSuccess(t, database.GetDB().Where("node_id=1 AND kind=?", "access").First(&task).Error)
	return task.Generation
}

func TestEditorRemarkPreservesQuotaPause(t *testing.T) {
	for _, reset := range []string{"periodic", "global", "card"} {
		t.Run(reset, func(t *testing.T) {
			s, now := pausedEditor(t)
			db := database.GetDB()
			data, base := editorCard(t, s)
			data["remark"] = "technical"
			requireNodeTestSuccess(t, submitCard(t, s, data, base))
			c := reload(t, db, 1)
			if c.Enable || !c.QuotaPaused || c.Up+c.Down != 100 || c.Remark != "technical" {
				t.Errorf("after edit: enabled=%v paused=%v usage=%d/%d", c.Enable, c.QuotaPaused, c.Up, c.Down)
			}
			if err := submitCard(t, s, data, base); !errors.Is(err, ErrClientRevision) {
				t.Fatalf("stale draft: %v", err)
			}
			before := accessTaskGeneration(t)
			switch reset {
			case "periodic":
				_, err := s.ResetClients(db, now+120)
				requireNodeTestSuccess(t, err)
			case "global":
				_, err := s.ResetAllClientsTraffic()
				requireNodeTestSuccess(t, err)
			case "card":
				form, stamp := editorCard(t, s)
				form["up"], form["down"], form["preserveTraffic"] = 0, 0, false
				requireNodeTestSuccess(t, submitCard(t, s, form, stamp))
			}
			got := reload(t, db, 1)
			if !got.HasAccessAt(now+120) || got.QuotaPaused || got.NodeGeneration <= c.NodeGeneration || accessTaskGeneration(t) <= before {
				t.Errorf("after reset: enabled=%v paused=%v generation=%d (was %d)", got.Enable, got.QuotaPaused, got.NodeGeneration, c.NodeGeneration)
			}
			if got.Up != 0 || got.Down != 0 || got.TotalUp != 43 || got.TotalDown != 67 {
				t.Fatal("reset did not carry over both counters exactly once")
			}
		})
	}
}
