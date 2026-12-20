package nodes

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

func TestExistingTaskChecksKeepTheQueueAndSequenceUnchanged(t *testing.T) {
	db, node, _ := fixture(t)
	for _, kind := range []string{"access", "structure", "resources"} {
		requireNodeTestSuccess(t, ensureNodeTask(db, node.Id, kind))
	}
	var before int64
	requireNodeTestSuccess(t, db.Raw("SELECT seq FROM sqlite_sequence WHERE name = ?", "node_tasks").Scan(&before).Error)
	var tasks []model.NodeTask
	requireNodeTestSuccess(t, db.Order("id").Find(&tasks).Error)
	for i := 0; i < 10; i++ {
		for _, kind := range []string{"access", "structure", "resources"} {
			requireNodeTestSuccess(t, ensureNodeTask(db, node.Id, kind))
		}
	}
	var after int64
	requireNodeTestSuccess(t, db.Raw("SELECT seq FROM sqlite_sequence WHERE name = ?", "node_tasks").Scan(&after).Error)
	var current []model.NodeTask
	requireNodeTestSuccess(t, db.Order("id").Find(&current).Error)
	if before != after || len(current) != len(tasks) {
		t.Fatal("checking existing work advanced the sequence or added tasks")
	}
	for i, task := range tasks {
		if current[i].Id != task.Id || current[i].Generation != task.Generation || current[i].State != task.State {
			t.Fatal("checking work changed a saved task")
		}
	}
}

func TestOwnedDNSRecheckDoesNotWriteUnchangedRecord(t *testing.T) {
	f := liveSetup(t, 1)
	cloud := newCloudFixture(t)
	profile := profileFixture(t, "token")
	_, err := ensureResourceRecord(context.Background(), f.nodes[0].Id, profile, fixtureZone, "node.example.com", "A", "192.0.2.1")
	requireNodeTestSuccess(t, err)
	var writes atomic.Int32
	requireNodeTestSuccess(t, f.db.Callback().Update().Before("gorm:update").Register("dns_recheck_writes", func(tx *gorm.DB) {
		if tx.Statement.Table == "node_dns_records" {
			writes.Add(1)
		}
	}))
	t.Cleanup(func() { f.db.Callback().Update().Remove("dns_recheck_writes") })
	_, err = ensureResourceRecord(context.Background(), f.nodes[0].Id, profile, fixtureZone, "node.example.com", "A", "192.0.2.1")
	requireNodeTestSuccess(t, err)
	if writes.Load() != 0 || cloud.Writes() != 1 {
		t.Fatal("unchanged owned DNS recheck wrote local or provider state")
	}
}

func TestIdleSamplesOnlyAdvanceTheTrafficReplayWatermark(t *testing.T) {
	db, node, client := fixture(t)
	now := time.Now()
	process := "11111111-1111-4111-8111-111111111111"
	node.AgentRunning = true
	node.AgentDigest = "fixture-agent"
	node.SingBoxVersion = "fixture-core"
	node.AgentObservedAt = now.Unix()
	node.LastSeen = now.Unix()
	node.TrafficProcess = process
	node.TrafficSampleAt = now.UnixNano()
	node.TrafficUp = 10
	node.TrafficDown = 20
	requireNodeTestSuccess(t, db.Save(&node).Error)
	requireNodeTestSuccess(t, db.Create(&model.NodeClientTraffic{NodeId: node.Id, ClientId: client.Id, Ledger: process, Up: 3, Down: 4}).Error)
	var writes atomic.Int32
	callback := func(tx *gorm.DB) {
		switch tx.Statement.Table {
		case "nodes", "node_client_traffic", "clients", "stats":
			writes.Add(1)
		}
	}
	requireNodeTestSuccess(t, db.Callback().Update().Before("gorm:update").Register("fixture_idle_writes", callback))
	requireNodeTestSuccess(t, db.Callback().Create().Before("gorm:create").Register("fixture_idle_writes", callback))
	t.Cleanup(func() {
		db.Callback().Update().Remove("fixture_idle_writes")
		db.Callback().Create().Remove("fixture_idle_writes")
	})
	status := nodeagent.StatusV2{Epoch: node.ControlEpoch, Running: true, AgentDigest: node.AgentDigest, SingBoxVersion: node.SingBoxVersion}
	sample := &nodeagent.TrafficSample{Process: process, Up: 10, Down: 20}
	for i := 0; i < 3; i++ {
		requireNodeTestSuccess(t, recordV2Health(node, status))
		requireNodeTestSuccess(t, recordNodeTraffic(db, node, sample, now.Add(time.Duration(i+1)*time.Second), 60))
		requireNodeTestSuccess(t, db.Transaction(func(tx *gorm.DB) error {
			return (&usageDelivery{started: now}).charge(tx, node.Id, client, process, nodeagent.UserTraffic{Up: 3, Down: 4})
		}))
	}
	if writes.Load() != 3 {
		t.Fatalf("idle observation issued %d writes instead of only replay checkpoints", writes.Load())
	}
	// Changes are never delayed until the periodic health checkpoint.
	status.Running = false
	requireNodeTestSuccess(t, recordV2Health(node, status))
	if writes.Load() != 4 {
		t.Fatal("changed health was not recorded immediately")
	}
}

func TestUnchangedSampleRejectsLateResponseFromPreviousProcess(t *testing.T) {
	db, node, _ := fixture(t)
	now := time.Now()
	oldProcess := &nodeagent.TrafficSample{Process: "11111111-1111-4111-8111-111111111111", Up: 100, Down: 200}
	newProcess := &nodeagent.TrafficSample{Process: "22222222-2222-4222-8222-222222222222", Up: 10, Down: 20}
	requireNodeTestSuccess(t, recordNodeTraffic(db, node, oldProcess, now, 60))
	requireNodeTestSuccess(t, recordNodeTraffic(db, node, newProcess, now.Add(time.Second), 60))
	requireNodeTestSuccess(t, recordNodeTraffic(db, node, newProcess, now.Add(3*time.Second), 60))
	// An older request may have been served by the previous process while a
	// slower earlier request already observed the newly started process.
	requireNodeTestSuccess(t, recordNodeTraffic(db, node, oldProcess, now.Add(2*time.Second), 60))
	var current model.Node
	requireNodeTestSuccess(t, db.First(&current, node.Id).Error)
	if current.TrafficProcess != newProcess.Process || current.TrafficUp != 10 || current.TrafficDown != 20 {
		t.Fatal("late response replaced the current process counters")
	}
}

func TestZeroTrafficOnNewProcessStillStoresResetBoundary(t *testing.T) {
	db, node, _ := fixture(t)
	now := time.Now()
	node.TrafficProcess = "11111111-1111-4111-8111-111111111111"
	node.TrafficUp = 8
	node.TrafficDown = 9
	requireNodeTestSuccess(t, db.Save(&node).Error)
	sample := &nodeagent.TrafficSample{Process: "22222222-2222-4222-8222-222222222222"}
	requireNodeTestSuccess(t, recordNodeTraffic(db, node, sample, now, 60))
	var current model.Node
	requireNodeTestSuccess(t, db.First(&current, node.Id).Error)
	if current.TrafficProcess != sample.Process || current.TrafficSampleAt != now.UnixNano() {
		t.Fatal("zero-traffic restart did not establish its cursor")
	}
}
