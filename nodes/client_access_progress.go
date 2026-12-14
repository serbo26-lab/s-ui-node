package nodes

import (
	"encoding/json"
	"errors"
	"reflect"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

// ClientAccessProgress observes native delivery evidence. It does not reconcile,
// generate credentials or mutate native checkpoints from a receipt read.
func ClientAccessProgress(tx *gorm.DB, client model.Client, now int64) (string, error) {
	targets, err := database.ClientNodeTargets(tx, []uint{client.Id})
	if err != nil || len(targets) == 0 {
		return "not_required", err
	}
	state := "applied"
	for _, id := range targets {
		current, err := clientNodeAccessProgress(tx, client, id, now)
		if err != nil {
			return "unavailable", err
		}
		if current == "unavailable" || (state != "unavailable" && current != "applied") {
			state = current
		}
	}
	return state, nil
}

func clientNodeAccessProgress(tx *gorm.DB, client model.Client, id uint, now int64) (string, error) {
	var node model.Node
	err := tx.First(&node, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "unavailable", nil
	}
	if err != nil {
		return "unavailable", err
	}
	if !managedNodeModel(node) {
		return "unavailable", nil
	}
	access, state, err := appliedAccessCheckpoint(tx, node)
	if err != nil || access == nil {
		return state, err
	}
	return clientMatchesAccess(tx, client, node, *access, now)
}

func appliedAccessCheckpoint(tx *gorm.DB, node model.Node) (*nodeagent.AccessSnapshot, string, error) {
	var task model.NodeTask
	err := tx.Where("node_id=? AND kind=?", node.Id, "access").Take(&task).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "unavailable", err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) || task.State != "done" {
		return nil, "pending", nil
	}
	var checkpoint model.NodeAccessState
	if err := tx.First(&checkpoint, "node_id=?", node.Id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "pending", nil
		}
		return nil, "unavailable", err
	}
	var access nodeagent.AccessSnapshot
	if checkpoint.AppliedRevision == 0 || json.Unmarshal(checkpoint.AppliedSnapshot, &access) != nil ||
		access.Validate() != nil || access.NodeID != uint64(node.Id) || access.Epoch != node.ControlEpoch ||
		access.Revision != checkpoint.AppliedRevision || access.Digest() != checkpoint.AppliedDigest {
		return nil, "pending", nil
	}
	return &access, "applied", nil
}

func clientMatchesAccess(tx *gorm.DB, client model.Client, node model.Node, access nodeagent.AccessSnapshot, now int64) (string, error) {
	var assignment model.ClientNode
	err := tx.Where("client_id=? AND node_id=?", client.Id, node.Id).Take(&assignment).Error
	if err != nil {
		return "unavailable", err
	}
	wanted := node.Enable && assignment.Active && client.Enable && (client.Expiry == 0 || client.Expiry > now)
	if node.RestoreAccessPending || (wanted && !node.AgentRunning) {
		return "pending", nil
	}
	name := effectiveUserName(tx, node, client)
	for _, grant := range access.Clients {
		if grant.TrafficID != clientTrafficID(client) && grant.Name != name {
			continue
		}
		if !wanted || grant.Name != name || grant.Expires != client.Expiry || !existingGrantCredentials(grant, client) {
			return "pending", nil
		}
		return "applied", nil
	}
	if wanted {
		return "pending", nil
	}
	return "applied", nil
}

func existingGrantCredentials(grant nodeagent.Grant, client model.Client) bool {
	var config map[string]json.RawMessage
	if json.Unmarshal(client.Config, &config) != nil || len(grant.Credentials) == 0 {
		return false
	}
	for kind, installed := range grant.Credentials {
		var expected, actual any
		if json.Unmarshal(config[kind], &expected) != nil || json.Unmarshal(installed, &actual) != nil || !reflect.DeepEqual(expected, actual) {
			return false
		}
	}
	return true
}
