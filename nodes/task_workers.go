package nodes

import (
	"context"
	"sync"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const nodeTaskNodeIDColumn = "nodes.id"
const nodeTaskFallback = 5 * time.Second
const resourceRecheck = time.Minute

func ensureNodeTask(tx *gorm.DB, id uint, kind string) error {
	return tx.Where("node_id = ? AND kind = ?", id, kind).
		Attrs(model.NodeTask{NodeId: id, Kind: kind, Generation: 1, State: "queued"}).
		Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "node_id"}, {Name: "kind"}}, DoNothing: true}).
		FirstOrCreate(&model.NodeTask{}).Error
}

type nodeTaskSignals struct{ access, structure, resources, agentUpdate chan struct{} }

func newTaskSignals() nodeTaskSignals {
	return nodeTaskSignals{make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)}
}

func (s nodeTaskSignals) notify() {
	for _, wake := range []chan struct{}{s.access, s.structure, s.resources, s.agentUpdate} {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func dueNodeTasks(db *gorm.DB, kind string, now int64) ([]uint, error) {
	query := db.Table("nodes").Select(nodeTaskNodeIDColumn).
		Joins("LEFT JOIN node_tasks AS task ON task.node_id = nodes.id AND task.kind = ?", kind).
		Joins("LEFT JOIN node_installations AS install ON install.node_id = nodes.id").
		Where("nodes.agent_protocol = ? AND nodes.assignment_mode = ? AND nodes.template_target_version > 0", 2, "node").
		Where("(install.node_id IS NULL OR install.removal_state = '')")
	if kind == agentUpdateTask {
		// Only a previously saved administrator request can launch an update.
		query = query.Where("task.id IS NOT NULL AND task.request_key <> ''")
	}
	if kind == "resources" {
		query = query.Joins("JOIN node_domain_bindings AS domain ON domain.node_id = nodes.id").Where("nodes.enable = ?", true)
	} else {
		query = query.Where("(task.id IS NULL OR task.state <> ?)", "done")
	}
	query = query.Where("(task.id IS NULL OR (task.state <> ? AND task.next_attempt <= ? AND task.lease_until < ?))", "rejected", now, now)
	var ids []uint
	err := query.Order(nodeTaskNodeIDColumn).Pluck(nodeTaskNodeIDColumn, &ids).Error
	return ids, err
}

func runNodeTaskLoop(ctx context.Context, kind string, wake <-chan struct{}, reconcile func(context.Context, uint) error) {
	ticker := time.NewTicker(nodeTaskFallback)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if ids, err := dueNodeTasks(database.GetDB(), kind, time.Now().Unix()); err == nil {
			parallel := 4
			if kind == "resources" || kind == agentUpdateTask {
				parallel = 2
			}
			runNodeWork(ctx, ids, parallel, reconcile)
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-ticker.C:
		}
	}
}

func runNodeWork(ctx context.Context, ids []uint, parallel int, work func(context.Context, uint) error) {
	limit := make(chan struct{}, parallel)
	var wait sync.WaitGroup
	for _, id := range ids {
		if jobRunning(id) {
			continue
		}
		select {
		case <-ctx.Done():
			wait.Wait()
			return
		case limit <- struct{}{}:
		}
		wait.Add(1)
		go func(id uint) { defer wait.Done(); defer func() { <-limit }(); _ = work(ctx, id) }(id)
	}
	wait.Wait()
}
