package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

var errNodeDNSCleanupRequired = errors.New("node_dns_cleanup_required")
var errNodeHostCleanupRequired = errors.New("node_host_cleanup_required")

func disableConfirmed(node model.Node) bool {
	if node.Enable || node.AppliedRevision == 0 || node.AppliedRevision != node.DesiredRevision {
		return false
	}
	var applied struct {
		Node     *Publication        `json:"node"`
		Inbounds []model.NodeInbound `json:"inbounds"`
	}
	return json.Unmarshal(node.AppliedSnapshot, &applied) == nil && applied.Node != nil && !applied.Node.Enable && len(applied.Inbounds) == 0
}

type nodeDeleteRequest struct {
	Id                   uint `json:"id"`
	DNSAlreadyRemoved    bool `json:"dns_already_removed"`
	ServerAlreadyStopped bool `json:"server_already_stopped,omitempty"`
}

func parseNodeDelete(data json.RawMessage) (nodeDeleteRequest, error) {
	var request nodeDeleteRequest
	data = bytes.TrimSpace(data)
	var err error
	if len(data) > 0 && data[0] == '{' {
		err = decodeJSON(data, &request, true)
	} else {
		err = json.Unmarshal(data, &request.Id)
	}
	if err != nil || request.Id == 0 {
		return request, errors.New("invalid_node_id")
	}
	return request, nil
}

// DeleteNode waits to contact the provider until all local deletion guards pass.
// A confirmed manual cleanup goes straight through the same database transaction.
func DeleteNode(ctx context.Context, data json.RawMessage, actor string) error {
	request, err := parseNodeDelete(data)
	if err != nil {
		return err
	}
	lock, _ := nodeLocks.LoadOrStore(request.Id, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	operation := provisionOperationLock(request.Id)
	if !operation.TryLock() {
		return errors.New("node_job_running")
	}
	defer operation.Unlock()
	for {
		err = Save("nodes", "del", data, actor)
		switch {
		case errors.Is(err, errNodeDNSCleanupRequired):
			if err = CleanupNodeDNS(ctx, request.Id, 0, actor); err != nil {
				return err
			}
		case errors.Is(err, errNodeHostCleanupRequired):
			if err = uninstallNodeHost(ctx, request.Id); err != nil {
				return err
			}
		default:
			if err == nil {
				invalidateNodeControl(request.Id)
			}
			return err
		}
	}
}

func uninstallNodeHost(parent context.Context, id uint) error {
	var install model.NodeInstallation
	if err := dbInstall(id, &install); err != nil {
		return err
	}
	if install.HostProtocol != 1 {
		return errHostAccessRequired
	}
	if err := claimNodeRemoval(id, install.OwnerID); err != nil {
		return err
	}
	invalidateNodeControl(id)
	// This is the only connection allowed after the durable removal gate.
	install.RemovalState = ""
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	client, err := connectSSH(ctx, &install, "")
	if err != nil {
		return errors.New("node_uninstall_failed")
	}
	defer client.Close()
	if err = verifyHostHelper(ctx, client, install); err != nil {
		return errors.New("node_uninstall_failed")
	}
	body, err := hostOperation(ctx, client, "uninstall", struct{}{})
	if err != nil {
		return errors.New("node_uninstall_failed")
	}
	var receipt struct {
		Uninstalled bool
		ID          uint
		Owner       string
	}
	if json.Unmarshal(body, &receipt) != nil || !receipt.Uninstalled || receipt.ID != id || receipt.Owner != install.OwnerID {
		return errors.New("node_uninstall_failed")
	}
	// Keep the receipt if the final purge transaction fails; retry needs no SSH.
	result := database.GetDB().Model(&model.NodeInstallation{}).Where("node_id = ? AND owner_id = ? AND removal_state = ?", id, install.OwnerID, "pending").Update("removal_state", "uninstalled")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("management_target_changed")
	}
	return nil
}

func claimNodeRemoval(id uint, owner string) error {
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		var jobs int64
		if err := tx.Model(&model.NodeJob{}).Where("node_id = ? AND state IN ?", id, []string{"queued", "running"}).Count(&jobs).Error; err != nil {
			return err
		}
		if jobs > 0 {
			return errors.New("node_job_running")
		}
		result := tx.Model(&model.NodeInstallation{}).Where("node_id = ? AND owner_id = ?", id, owner).Update("removal_state", "pending")
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("management_target_changed")
		}
		return nil
	})
}
