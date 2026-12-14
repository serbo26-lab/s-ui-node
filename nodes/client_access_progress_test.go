package nodes

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
)

func TestClientAccessProgressObservesNativeCheckpointsWithoutGeneratingCredentials(t *testing.T) {
	db, node, client := fixture(t)
	confirm(t, db, node)
	var checkpoint model.NodeAccessState
	requireNodeTestSuccess(t, db.First(&checkpoint, "node_id=?", node.Id).Error)
	var access nodeagent.AccessSnapshot
	requireNodeTestSuccess(t, json.Unmarshal(checkpoint.AppliedSnapshot, &access))
	requireNodeTestSuccess(t, db.Model(&checkpoint).Update("applied_digest", access.Digest()).Error)
	task := model.NodeTask{NodeId: node.Id, Kind: "access", Generation: 1, State: "done"}
	requireNodeTestSuccess(t, db.Where("node_id=? AND kind=?", node.Id, "access").Delete(&model.NodeTask{}).Error)
	requireNodeTestSuccess(t, db.Create(&task).Error)
	requireNodeTestSuccess(t, db.First(&client, client.Id).Error)
	before := client
	state, err := ClientAccessProgress(db, client, time.Now().Unix())
	if err != nil || state != "applied" {
		t.Fatal("matching native access evidence was not recognized")
	}
	var after model.Client
	requireNodeTestSuccess(t, db.First(&after, client.Id).Error)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("progress read generated or rewrote native credentials")
	}
	client.Expiry = time.Now().Unix() + 86400
	state, err = ClientAccessProgress(db, client, time.Now().Unix())
	if err != nil || state != "pending" {
		t.Fatal("old access acknowledgement proved a newer expiry")
	}
	client = before
	requireNodeTestSuccess(t, db.Model(&checkpoint).Update("applied_digest", "invalid").Error)
	state, err = ClientAccessProgress(db, client, time.Now().Unix())
	if err != nil || state != "pending" {
		t.Fatal("unverified applied snapshot was accepted")
	}
}
