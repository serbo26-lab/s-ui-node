package service

import (
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestCommittedQuotaChangesWakeNodeDelivery(t *testing.T) {
	db := wholeNodeDB(t)
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", map[string]any{
		"name": "at-limit", "enable": true, "config": map[string]any{}, "inbounds": []uint{21}, "nodes": []uint{1}, "links": []any{},
	}))
	requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("id = ?", 1).Updates(map[string]any{"volume": 100, "up": 40, "down": 60}).Error)
	// Read through the pool, like the node worker. A synchronous observer can
	// consume an early queue hint before the writer's WAL commit is visible.
	var visible []bool
	stop := database.InstallNodeTaskNotifier(func() {
		var row model.Client
		requireNodeTestSuccess(t, db.First(&row, 1).Error)
		var task model.NodeTask
		requireNodeTestSuccess(t, db.Where("node_id = ? AND kind = ?", 1, "access").First(&task).Error)
		if task.State == "queued" {
			visible = append(visible, row.Enable)
		}
	})
	defer stop()
	service := ClientService{}
	for _, step := range []struct {
		name    string
		run     func() ([]uint, error)
		enabled bool
	}{
		{"quota", service.DepleteClients, false},
		{"reset", service.ResetAllClientsTraffic, true},
	} {
		visible = nil
		requireNodeTestSuccess(t, db.Model(&model.NodeTask{}).Where("node_id = ? AND kind = ?", 1, "access").Update("state", "done").Error)
		_, err := step.run()
		requireNodeTestSuccess(t, err)
		if len(visible) == 0 || visible[len(visible)-1] != step.enabled {
			t.Errorf("%s: no wake-up with the committed queue and client state, observed %v", step.name, visible)
		}
	}
}
