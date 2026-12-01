package nodes

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

func TestTaskWorkersSkipCompletedRejectedLeasedAndBackedOffWork(t *testing.T) {
	db, node, _ := fixture(t)
	node.AgentProtocol = 2
	node.AssignmentMode = model.NodeAssignmentWhole
	node.TemplateTargetVersion = 1
	requireNodeTestSuccess(t, db.Save(&node).Error)
	task := model.NodeTask{NodeId: node.Id, Kind: "access", Generation: 1, State: "done"}
	requireNodeTestSuccess(t, db.Create(&task).Error)
	now := time.Now().Unix()
	for _, state := range []model.NodeTask{
		{State: "done"}, {State: "rejected"}, {State: "queued", NextAttempt: now + 60}, {State: "queued", LeaseUntil: now + 60},
	} {
		requireNodeTestSuccess(t, db.Model(&task).Updates(map[string]any{"state": state.State, "next_attempt": state.NextAttempt, "lease_until": state.LeaseUntil}).Error)
		ids, err := dueNodeTasks(db, "access", now)
		requireNodeTestSuccess(t, err)
		if len(ids) != 0 {
			t.Fatal("idle or unavailable task was selected", state.State)
		}
	}
	requireNodeTestSuccess(t, db.Model(&task).Updates(map[string]any{"state": "queued", "next_attempt": 0, "lease_until": 0}).Error)
	ids, err := dueNodeTasks(db, "access", now)
	requireNodeTestSuccess(t, err)
	if len(ids) != 1 || ids[0] != node.Id {
		t.Fatal("queued task was not selected")
	}
	requireNodeTestSuccess(t, db.Create(&model.NodeInstallation{NodeId: node.Id, RemovalState: "pending"}).Error)
	ids, err = dueNodeTasks(db, "access", now)
	requireNodeTestSuccess(t, err)
	if len(ids) != 0 {
		t.Fatal("removing node was selected")
	}
}

func TestTaskWorkerProcessesCommittedChangeWithNotificationHint(t *testing.T) {
	db, node, _ := fixture(t)
	node.AgentProtocol = 2
	node.AssignmentMode = model.NodeAssignmentWhole
	node.TemplateTargetVersion = 1
	requireNodeTestSuccess(t, db.Save(&node).Error)
	task := model.NodeTask{NodeId: node.Id, Kind: "access", Generation: 1, State: "done"}
	requireNodeTestSuccess(t, db.Create(&task).Error)
	signals := newTaskSignals()
	stop := database.InstallNodeTaskNotifier(signals.notify)
	defer stop()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reached := make(chan uint, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runNodeTaskLoop(ctx, "access", signals.access, func(_ context.Context, id uint) error {
			reached <- id
			return db.Model(&task).Update("state", "done").Error
		})
	}()
	requireNodeTestSuccess(t, db.Transaction(func(tx *gorm.DB) error { return database.QueueNodeTasks(tx, []uint{node.Id}, "access") }))
	select {
	case id := <-reached:
		if id != node.Id {
			t.Fatal("wrong task woke")
		}
	case <-time.After(7 * time.Second):
		t.Fatal("committed task was lost after a notification hint")
	}
	cancel()
	<-done
}

func TestObservationsOnlyQueueDriftOnceAndPreserveTaskBackoff(t *testing.T) {
	db, node, _ := fixture(t)
	node.AppliedRevision = 2
	snapshot := Snapshot{}
	snapshot.Deployment.Revision = 2
	snapshot.Deployment.Config = json.RawMessage(`{"inbounds":[]}`)
	node.AppliedSnapshot, _ = json.Marshal(snapshot)
	requireNodeTestSuccess(t, db.Save(&node).Error)
	requireNodeTestSuccess(t, db.Create(&model.NodeAccessState{NodeId: node.Id, DesiredRevision: 3, AppliedRevision: 3, AppliedDigest: "fixture-access-digest"}).Error)
	task := model.NodeTask{NodeId: node.Id, Kind: "structure", Generation: 1, State: "done"}
	requireNodeTestSuccess(t, db.Create(&task).Error)
	spec := nodeagent.Structure{NodeID: uint64(node.Id), Epoch: node.ControlEpoch, Revision: 2, Config: snapshot.Deployment.Config}
	status := nodeagent.StatusV2{Running: true, SpecRevision: 2, SpecDigest: spec.Digest(), AccessRevision: 3, AccessDigest: "fixture-access-digest", AppliedAccessRevision: 3, AppliedAccessDigest: "fixture-access-digest"}
	requireNodeTestSuccess(t, queueObservedDrift(node, status))
	requireNodeTestSuccess(t, db.First(&task, task.Id).Error)
	if task.State != "done" || task.Generation != 1 {
		t.Fatal("unchanged observation queued work")
	}
	status.SpecDigest = "fixture-conflicting-digest"
	requireNodeTestSuccess(t, queueObservedDrift(node, status))
	requireNodeTestSuccess(t, db.First(&task, task.Id).Error)
	if task.State != "queued" || task.Generation != 2 {
		t.Fatal("structural drift was not queued")
	}
	retry := time.Now().Add(time.Minute).Unix()
	requireNodeTestSuccess(t, db.Model(&task).Update("next_attempt", retry).Error)
	requireNodeTestSuccess(t, queueObservedDrift(node, status))
	requireNodeTestSuccess(t, db.First(&task, task.Id).Error)
	if task.Generation != 2 || task.NextAttempt != retry {
		t.Fatal("repeated observation reset delivery backoff")
	}
}
