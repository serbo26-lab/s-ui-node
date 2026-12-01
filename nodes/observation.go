package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

const nodeObservationInterval = 5 * time.Second

type observationRetry struct {
	database   *gorm.DB
	generation uint64
	attempts   uint
	next       time.Time
}

func observeNodesLoop(ctx context.Context) {
	ticker := time.NewTicker(nodeObservationInterval)
	defer ticker.Stop()
	var mu sync.Mutex
	retries := map[uint]observationRetry{}
	observe := func(ctx context.Context, id uint) error {
		db := database.GetDB()
		var node model.Node
		if err := db.First(&node, id).Error; err != nil {
			return err
		}
		mu.Lock()
		retry := retries[id]
		mu.Unlock()
		if retry.database == db && retry.generation == node.ManagementGeneration && time.Now().Before(retry.next) {
			return nil
		}
		err := observeNode(ctx, node)
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			delete(retries, id)
		} else {
			if retry.database != db || retry.generation != node.ManagementGeneration {
				retry = observationRetry{database: db, generation: node.ManagementGeneration}
			}
			retry.attempts++
			retry.next = time.Now().Add(nodeObservationInterval * time.Duration(1<<min(retry.attempts-1, 4)))
			retries[id] = retry
		}
		return err
	}
	for {
		if ctx.Err() != nil {
			return
		}
		var ids []uint
		db := database.GetDB()
		if db.Table("nodes").Joins("LEFT JOIN node_installations AS install ON install.node_id = nodes.id").Where("nodes.agent_protocol = ? AND nodes.assignment_mode = ? AND nodes.template_target_version > 0", 2, model.NodeAssignmentWhole).Where("(install.node_id IS NULL OR install.removal_state = '')").Pluck("nodes.id", &ids).Error == nil {
			live := make(map[uint]bool, len(ids))
			for _, id := range ids {
				live[id] = true
			}
			mu.Lock()
			for id, retry := range retries {
				if !live[id] || retry.database != db {
					delete(retries, id)
				}
			}
			mu.Unlock()
			runNodeWork(ctx, ids, 4, observe)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func observeNode(ctx context.Context, node model.Node) error {
	client, release, err := controlClient(ctx, node)
	if err == nil {
		defer release()
		var status nodeagent.StatusV2
		status, err = getStatusV2(ctx, client, node)
		if err == nil {
			if err = queueObservedDrift(node, status); err != nil {
				return err
			}
			return observeStructure(database.GetDB(), node, status)
		}
	}
	if ctx.Err() == nil && node.LastError == "" {
		code := "control_unreachable"
		if err.Error() == "agent_epoch_changed_recovery_required" {
			code = err.Error()
		}
		_ = database.GetDB().Model(&model.Node{}).Where("id = ? AND management_generation = ? AND control_epoch = ? AND last_error = ''", node.Id, node.ManagementGeneration, node.ControlEpoch).Update("last_error", code).Error
	}
	return err
}

func queueObservedDrift(node model.Node, status nodeagent.StatusV2) error {
	db := database.GetDB()
	var snapshot Snapshot
	_ = json.Unmarshal(node.AppliedSnapshot, &snapshot)
	spec := nodeagent.Structure{NodeID: uint64(node.Id), Epoch: node.ControlEpoch, Revision: status.SpecRevision, Config: snapshot.Deployment.Config}
	if status.BootstrapPending || !status.Running || status.SpecRevision != node.AppliedRevision || status.SpecDigest != spec.Digest() {
		if err := queueObservedTask(db, node, "structure"); err != nil {
			return err
		}
	}
	var access model.NodeAccessState
	if err := db.First(&access, whereNodeID, node.Id).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if node.RestoreAccessPending || status.BootstrapPending || !status.Running || access.DesiredRevision != access.AppliedRevision || status.AccessRevision != access.DesiredRevision || status.AccessDigest != access.AppliedDigest || status.AppliedAccessRevision != access.AppliedRevision || status.AppliedAccessDigest != access.AppliedDigest {
		return queueObservedTask(db, node, "access")
	}
	if node.LastError == "control_unreachable" {
		return db.Model(&model.Node{}).Where("id = ? AND management_generation = ? AND last_error = ?", node.Id, node.ManagementGeneration, "control_unreachable").Update("last_error", "").Error
	}
	return nil
}

func queueObservedTask(db *gorm.DB, node model.Node, kind string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var current model.Node
		if err := tx.First(&current, node.Id).Error; err != nil {
			return err
		}
		if current.ManagementGeneration != node.ManagementGeneration || current.ControlEpoch != node.ControlEpoch {
			return nil
		}
		var task model.NodeTask
		result := tx.Where("node_id = ? AND kind = ?", node.Id, kind).Find(&task)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 || task.State == "done" {
			return database.QueueNodeTasks(tx, []uint{node.Id}, kind)
		}
		return nil
	})
}
