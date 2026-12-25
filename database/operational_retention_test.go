package database

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
)

func TestOperationalRetentionProtectsRecoveryAndPendingState(t *testing.T) {
	requireNodeTestSuccess(t, InitDB(filepath.Join(t.TempDir(), "panel.db")))
	now := time.Now()
	old := now.AddDate(0, 0, -40).Unix()
	nodes := []model.Node{
		{Id: 1, Name: "stable", AgentRunning: true, LastSeen: now.Unix(), AppliedRevision: 25, DesiredRevision: 25},
		{Id: 2, Name: "pending", AgentRunning: true, LastSeen: now.Unix(), AppliedRevision: 24, DesiredRevision: 25},
		{Id: 3, Name: "restoring", AgentRunning: true, LastSeen: now.Unix(), AppliedRevision: 25, DesiredRevision: 25, RestoreCertificatePending: true},
		{Id: 4, Name: "offline", AgentRunning: true, LastSeen: old, AppliedRevision: 25, DesiredRevision: 25},
		{Id: 5, Name: "leased", AgentRunning: true, LastSeen: now.Unix(), AppliedRevision: 25, DesiredRevision: 25},
	}
	requireNodeTestSuccess(t, db.Create(&nodes).Error)
	seedOperationalHistory(t, nodes, old, now.Unix())
	requireNodeTestSuccess(t, db.Create(&model.NodeTask{NodeId: 5, Kind: "structure", State: "done", LeaseUntil: now.Unix() + 60}).Error)
	requireNodeTestSuccess(t, db.Create(&model.NodeTask{NodeId: 5, Kind: "resources", State: "queued"}).Error)
	requireNodeTestSuccess(t, PruneOperationalHistory(db, now))
	for _, node := range nodes {
		var deployments, certificates int64
		requireNodeTestSuccess(t, db.Model(&model.NodeDeployment{}).Where("node_id = ?", node.Id).Count(&deployments).Error)
		requireNodeTestSuccess(t, db.Model(&model.NodeCertificateVersion{}).Where("node_id = ?", node.Id).Count(&certificates).Error)
		wantDeployments, wantCertificates := int64(25), int64(5)
		if node.Id == 1 {
			wantDeployments, wantCertificates = 21, 3
		}
		if deployments != wantDeployments || certificates != wantCertificates {
			t.Fatalf("node %d: deployments=%d certificates=%d", node.Id, deployments, certificates)
		}
	}
	var current model.NodeDeployment
	requireNodeTestSuccess(t, db.First(&current, "node_id = ? AND revision = ?", 1, 25).Error)
	var certificate model.NodeCertificateVersion
	requireNodeTestSuccess(t, db.First(&certificate, "node_id = ? AND version = ?", 1, 5).Error)
}

func seedOperationalHistory(t *testing.T, nodes []model.Node, old, recent int64) {
	t.Helper()
	for _, node := range nodes {
		for revision := uint64(1); revision <= 25; revision++ {
			created := old
			if revision == 1 {
				created = recent
			} // recent record even if revision was low
			requireNodeTestSuccess(t, db.Create(&model.NodeDeployment{NodeId: node.Id, Revision: revision, Created: created}).Error)
		}
		binding := model.NodeCertificateBinding{NodeId: node.Id, State: "installed", CurrentVersion: 5, AppliedRevision: 8, DesiredRevision: 8}
		if node.Id == 2 {
			binding.DesiredRevision++
		}
		requireNodeTestSuccess(t, db.Create(&binding).Error)
		for version := uint64(1); version <= 5; version++ {
			requireNodeTestSuccess(t, db.Create(&model.NodeCertificateVersion{NodeId: node.Id, Version: version, Created: old}).Error)
		}
	}
}
