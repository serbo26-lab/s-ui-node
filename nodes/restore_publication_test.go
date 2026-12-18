package nodes

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

func requirePublishedCount(t *testing.T, db *gorm.DB, client model.Client, want int) {
	t.Helper()
	links, err := ClientInbounds(db, client)
	requireNodeTestSuccess(t, err)
	if len(links) != want {
		t.Fatalf("published %d links, want %d", len(links), want)
	}
}

func TestRestorePublicationRequiresFreshConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		drift bool
	}{{"same-structure", false}, {"newer-structure", true}} {
		t.Run(tc.name, func(t *testing.T) { checkRestorePublication(t, tc.drift) })
	}
}

func checkRestorePublication(t *testing.T, drift bool) {
	db, node, client := fixture(t)
	runtime := &panelSafeRuntime{}
	manager := nodeagent.NewManagerV2(uint64(node.Id), nodeagent.FileStoreV2{Directory: t.TempDir()}, runtime)
	requireNodeTestSuccess(t, manager.Restore())
	defer manager.Close()
	attachFixtureAgent(t, db, &node, manager)
	requireNodeTestSuccess(t, Reconcile(t.Context(), node.Id))
	requirePublishedCount(t, db, client, 1)
	var archived model.NodeAccessState
	requireNodeTestSuccess(t, db.First(&archived, whereNodeID, node.Id).Error)
	requireNodeTestSuccess(t, db.First(&node, node.Id).Error)
	oldStatus := manager.Status()

	requireNodeTestSuccess(t, db.Model(&client).Update("enable", false).Error)
	requireNodeTestSuccess(t, database.QueueClientNodeAccess(db, []uint{client.Id}))
	requireNodeTestSuccess(t, ReconcileAccess(t.Context(), node.Id))
	if drift {
		var snapshot Snapshot
		requireNodeTestSuccess(t, json.Unmarshal(node.AppliedSnapshot, &snapshot))
		requireNodeTestSuccess(t, manager.ApplyStructure(nodeagent.Structure{NodeID: uint64(node.Id), Epoch: node.ControlEpoch, Revision: oldStatus.SpecRevision + 1, Config: snapshot.Deployment.Config}))
	}
	newer := manager.Status()

	// Import an older, enabled client while the agent still denies it.
	requireNodeTestSuccess(t, db.Save(&archived).Error)
	requireNodeTestSuccess(t, db.Model(&client).Update("enable", true).Error)
	requireNodeTestSuccess(t, db.Model(&node).Update("restore_access_pending", true).Error)
	requirePublishedCount(t, db, client, 0)

	// Interrupt delivery after the transaction consumed the one-shot restore.
	desired, err := prepareAccess(db, node, newer)
	requireNodeTestSuccess(t, err)
	if desired.Revision <= newer.AccessRevision {
		t.Fatal("restored intent reused an old revision")
	}
	requireNodeTestSuccess(t, db.First(&node, node.Id).Error)
	if node.RestoreAccessPending {
		t.Fatal("restore authority was left open")
	}
	requirePublishedCount(t, db, client, 0)
	requireNodeTestSuccess(t, observeStructure(db, node, oldStatus))
	requirePublishedCount(t, db, client, 0)

	// A refused runtime update leaves the new access intent durable, but
	// does not prove that the restored client is accepted by the runtime.
	runtime.reject = true
	if err := manager.ApplyAccess(desired); err == nil {
		t.Fatal("fixture accepted a refused runtime update")
	}
	runtime.reject = false
	requirePublishedCount(t, db, client, 0)
	// Simulate a lost response. The agent applied access but the panel must
	// independently reconcile it before publication, including its structure.
	requireNodeTestSuccess(t, manager.ApplyAccess(desired))
	requirePublishedCount(t, db, client, 0)
	requireNodeTestSuccess(t, ReconcileAccess(t.Context(), node.Id))
	if drift {
		requirePublishedCount(t, db, client, 0)
		requireNodeTestSuccess(t, Reconcile(t.Context(), node.Id))
		if manager.Status().SpecRevision <= newer.SpecRevision {
			t.Fatal("restored structure not confirmed above the agent checkpoint")
		}
	}
	requirePublishedCount(t, db, client, 1)
	if manager.Status().AccessRevision != desired.Revision {
		t.Fatal("recovery duplicated the restored intent")
	}
}

func TestPublicationSurvivesOrdinarySchemaUpgrade(t *testing.T) {
	db, node, client := fixture(t)
	confirm(t, db, node)
	requirePublishedCount(t, db, client, 1)
	requireNodeTestSuccess(t, db.Migrator().DropColumn(&model.Node{}, "restore_publication_pending"))
	requireNodeTestSuccess(t, db.AutoMigrate(&model.Node{}))
	requirePublishedCount(t, db, client, 1)
}

func TestRestorePublicationChecksV2Status(t *testing.T) {
	db, node, client := fixture(t)
	manager := nodeagent.NewManagerV2(uint64(node.Id), nodeagent.FileStoreV2{Directory: t.TempDir()}, &panelSafeRuntime{})
	requireNodeTestSuccess(t, manager.Restore())
	defer manager.Close()
	attachFixtureAgent(t, db, &node, manager)
	requireNodeTestSuccess(t, Reconcile(t.Context(), node.Id))
	requireNodeTestSuccess(t, db.Model(&node).Update("restore_publication_pending", true).Error)
	requireNodeTestSuccess(t, db.First(&node, node.Id).Error)
	initial := manager.Status()
	for _, tc := range []struct {
		name   string
		change func(*nodeagent.StatusV2)
	}{
		{"bootstrap", func(s *nodeagent.StatusV2) { s.BootstrapPending = true }},
		{"stopped", func(s *nodeagent.StatusV2) { s.Running = false }},
		{"wrong-node", func(s *nodeagent.StatusV2) { s.NodeID++ }},
		{"wrong-epoch", func(s *nodeagent.StatusV2) { s.Epoch = "other" }},
		{"wrong-protocol", func(s *nodeagent.StatusV2) { s.Protocol = 1 }},
		{"wrong-structure", func(s *nodeagent.StatusV2) { s.SpecDigest = "other" }},
		{"later-intent", func(s *nodeagent.StatusV2) { s.AccessRevision++ }},
		{"wrong-access", func(s *nodeagent.StatusV2) { s.AppliedAccessDigest = "other"; s.AccessDigest = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := initial
			tc.change(&changed)
			requireNodeTestSuccess(t, db.Transaction(func(tx *gorm.DB) error { return confirmRestoredPublication(tx, node, changed) }))
			requirePublishedCount(t, db, client, 0)
		})
	}
	// A v2 agent predating the optional capability fields still supplies both
	// the structure and access digests needed for restored links.
	legacy := nodeagent.StatusV2{
		Protocol: initial.Protocol, NodeID: initial.NodeID, Epoch: initial.Epoch, Running: true,
		SpecRevision: initial.SpecRevision, SpecDigest: initial.SpecDigest,
		AccessRevision: initial.AccessRevision, AccessDigest: initial.AccessDigest,
		AppliedAccessRevision: initial.AppliedAccessRevision, AppliedAccessDigest: initial.AppliedAccessDigest,
	}
	requireNodeTestSuccess(t, observeStructure(db, node, legacy))
	requirePublishedCount(t, db, client, 1)
}
