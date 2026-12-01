package nodes

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestManagedDeletionRequiresDurableUninstallReceipt(t *testing.T) {
	db, node, _ := fixture(t)
	node.Enable = false
	node.AppliedRevision = 1
	node.DesiredRevision = 1
	node.AppliedSnapshot, _ = json.Marshal(Snapshot{Node: Publication{Enable: false}})
	requireNodeTestSuccess(t, db.Save(&node).Error)
	install := model.NodeInstallation{NodeId: node.Id, OwnerID: strings.Repeat("a", 32), PrivateKey: "fixture-sealed-key"}
	requireNodeTestSuccess(t, db.Create(&install).Error)
	if err := Save("nodes", "del", json.RawMessage(`1`), "test"); !errors.Is(err, errNodeHostCleanupRequired) {
		t.Fatal("cleanup guard bypassed", err)
	}
	requireNodeTestSuccess(t, claimNodeRemoval(node.Id, install.OwnerID))
	requireNodeTestSuccess(t, db.First(&install, whereNodeID, node.Id).Error)
	if err := Save("nodes", "edit", json.RawMessage(`{"id":1,"enable":true}`), "test"); err == nil || err.Error() != "node_removal_pending" {
		t.Fatal("node changed during removal", err)
	}
	if install.RemovalState != "pending" {
		t.Fatal("removal intent not durable")
	}
	if _, err := connectSSH(t.Context(), &install, ""); err == nil || err.Error() != "node_removal_pending" {
		t.Fatal("normal operations allowed during removal", err)
	}
	requireNodeTestSuccess(t, db.Model(&install).Update("removal_state", "uninstalled").Error)
	// Simulate retry after remote cleanup succeeded but the earlier purge did not.
	requireNodeTestSuccess(t, DeleteNode(t.Context(), json.RawMessage(`1`), "test"))
	var count int64
	requireNodeTestSuccess(t, db.Model(&model.NodeInstallation{}).Where(whereNodeID, node.Id).Count(&count).Error)
	if count != 0 {
		t.Fatal("installation receipt was not purged")
	}
}

func TestRemovalDoesNotRaceQueuedBootstrap(t *testing.T) {
	db, node, _ := fixture(t)
	install := model.NodeInstallation{NodeId: node.Id, OwnerID: strings.Repeat("a", 32)}
	requireNodeTestSuccess(t, db.Create(&install).Error)
	job := model.NodeJob{Id: "fixture-queued-job", NodeId: node.Id, State: "queued"}
	requireNodeTestSuccess(t, db.Create(&job).Error)
	if err := claimNodeRemoval(node.Id, install.OwnerID); err == nil || err.Error() != "node_job_running" {
		t.Fatal("removal overtook queued bootstrap", err)
	}
	requireNodeTestSuccess(t, db.First(&install, whereNodeID, node.Id).Error)
	if install.RemovalState != "" {
		t.Fatal("failed claim changed installation")
	}
}

func TestManagedUninstallCanStopAnUnacknowledgedAgent(t *testing.T) {
	db, node, _ := fixture(t)
	requireNodeTestSuccess(t, db.Model(&node).Update("enable", false).Error)
	install := model.NodeInstallation{NodeId: node.Id, OwnerID: strings.Repeat("a", 32), PrivateKey: "fixture-sealed-key"}
	requireNodeTestSuccess(t, db.Create(&install).Error)
	if err := Save("nodes", "del", json.RawMessage(`1`), "test"); !errors.Is(err, errNodeHostCleanupRequired) {
		t.Fatal("SSH uninstall was blocked by missing agent acknowledgement", err)
	}
}
