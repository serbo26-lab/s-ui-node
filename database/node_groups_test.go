package database

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestExistingClientNodesRemainManualAfterAddingGroups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "previous.db")
	previous, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, previous.Exec("CREATE TABLE client_nodes (client_id integer, node_id integer, active numeric, generation integer NOT NULL DEFAULT 1, PRIMARY KEY(client_id,node_id))").Error)
	requireNodeTestSuccess(t, previous.Exec("INSERT INTO client_nodes VALUES (1,1,1,3),(1,2,0,4)").Error)
	requireNodeTestSuccess(t, previous.Exec("CREATE TABLE node_groups (node_id integer, `group` text, PRIMARY KEY(node_id,`group`))").Error)
	requireNodeTestSuccess(t, previous.Exec("INSERT INTO node_groups VALUES (1, 'existing')").Error)
	connection, err := previous.DB()
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, connection.Close())
	requireNodeTestSuccess(t, InitDB(path))
	current, err := db.DB()
	requireNodeTestSuccess(t, err)
	t.Cleanup(func() { _ = current.Close() })
	var group model.NodeGroup
	requireNodeTestSuccess(t, db.First(&group).Error)
	if group.Group != "existing" || group.WarpOnly {
		t.Fatal("migration changed existing group publication")
	}
	var rows []model.ClientNode
	requireNodeTestSuccess(t, db.Order("node_id").Find(&rows).Error)
	if len(rows) != 2 || !rows[0].Active || !rows[0].IsManual() || rows[0].Generation != 3 || rows[1].Active || rows[1].Generation != 4 {
		t.Fatal("migration changed assignments or revocation generations")
	}
}

func TestNativeBackupPreservesGroupRulesAndAssignmentSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "current.db")
	requireNodeTestSuccess(t, InitDB(path))
	connection, err := db.DB()
	requireNodeTestSuccess(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	requireNodeTestSuccess(t, db.Create(&model.Node{Id: 1, GroupRevision: 7}).Error)
	requireNodeTestSuccess(t, db.Create(&model.NodeGroup{NodeId: 1, Group: "example-group", WarpOnly: true}).Error)
	requireNodeTestSuccess(t, db.Model(&model.ClientNode{}).Create(map[string]any{
		"client_id": 1, "node_id": 1, "active": true, "manual": false, "generation": 3,
	}).Error)
	contents, err := GetDb("")
	requireNodeTestSuccess(t, err)
	backupPath := filepath.Join(t.TempDir(), "backup.db")
	requireNodeTestSuccess(t, os.WriteFile(backupPath, contents, 0600))
	backup, err := gorm.Open(sqlite.Open(backupPath), &gorm.Config{})
	requireNodeTestSuccess(t, err)
	backupConnection, err := backup.DB()
	requireNodeTestSuccess(t, err)
	t.Cleanup(func() { _ = backupConnection.Close() })
	var node model.Node
	var group model.NodeGroup
	var grant model.ClientNode
	requireNodeTestSuccess(t, backup.First(&node, 1).Error)
	requireNodeTestSuccess(t, backup.First(&group).Error)
	requireNodeTestSuccess(t, backup.First(&grant).Error)
	if node.GroupRevision != 7 || group.Group != "example-group" || !group.WarpOnly || !grant.Active || grant.IsManual() || grant.Generation != 3 {
		t.Fatal("native backup lost group revision, membership or assignment source")
	}
}
