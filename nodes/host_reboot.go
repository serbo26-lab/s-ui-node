package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodehost"
)

var errNodeRebootConflict = errors.New("node_reboot_conflict")
var errNodeRebootFailed = errors.New("node_reboot_failed")

type NodeRebootRequest struct {
	NodeID     uint   `json:"node_id"`
	Generation uint64 `json:"expected_generation"`
	RequestKey string `json:"request_key"`
}

func validateNodeReboot(request NodeRebootRequest, node model.Node, install model.NodeInstallation) error {
	if request.NodeID == 0 || !updateRequestKey.MatchString(request.RequestKey) ||
		request.NodeID != node.Id || request.Generation != node.ManagementGeneration ||
		!managedNodeModel(node) || !install.Ready || install.RemovalState != "" {
		return errNodeRebootConflict
	}
	if install.HostProtocol != 1 {
		return errHostAccessRequired
	}
	return nil
}

// Reboots are explicit, bounded requests. They are never replayed by a worker
// after restoring a database or reconnecting a previously unavailable host.
func RebootNode(parent context.Context, request NodeRebootRequest, actor string) error {
	if request.NodeID == 0 || !updateRequestKey.MatchString(request.RequestKey) {
		return errNodeRebootConflict
	}
	operation := provisionOperationLock(request.NodeID)
	if !operation.TryLock() {
		return errAgentUpgradeWaiting
	}
	defer operation.Unlock()
	if jobRunning(request.NodeID) || agentUpgradeRunning(request.NodeID) {
		return errAgentUpgradeWaiting
	}
	db := database.GetDB()
	var node model.Node
	var install model.NodeInstallation
	if err := db.First(&node, request.NodeID).Error; err != nil {
		return err
	}
	if err := db.First(&install, whereNodeID, request.NodeID).Error; err != nil {
		return err
	}
	if err := validateNodeReboot(request, node, install); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	client, _, err := managedTransport(ctx, node.Id)
	if err != nil {
		return errNodeRebootFailed
	}
	info, err := hostOperation(ctx, client, "info", struct{}{})
	if err != nil {
		return errNodeRebootFailed
	}
	var capability struct {
		Maintenance int `json:"maintenance"`
	}
	if json.Unmarshal(info, &capability) != nil || capability.Maintenance != 1 {
		return errHostAccessRequired
	}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if err := db.Create(&model.Changes{DateTime: time.Now().Unix(), Actor: actor, Key: "node-reboot", Action: "update", Obj: body}).Error; err != nil {
		return err
	}
	response, err := hostOperation(ctx, client, "reboot", nodehost.RebootRequest{RequestKey: request.RequestKey, RequestedAt: time.Now().Unix()})
	var receipt struct {
		Accepted bool `json:"accepted"`
	}
	if err != nil || json.Unmarshal(response, &receipt) != nil || !receipt.Accepted {
		return errNodeRebootFailed
	}
	invalidateNodeControl(node.Id)
	return nil
}
