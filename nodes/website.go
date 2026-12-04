package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

type WebsiteRequest struct {
	NodeID             uint   `json:"node_id"`
	ExpectedVersion    uint64 `json:"expected_version"`
	ExpectedGeneration uint64 `json:"expected_generation"`
	Enabled            bool   `json:"enabled"`
}

func validateWebsiteRequest(node model.Node, request WebsiteRequest) error {
	if request.NodeID == 0 || !managedNodeModel(node) || request.NodeID != node.Id ||
		request.ExpectedVersion != node.SettingsVersion || request.ExpectedGeneration != node.ManagementGeneration {
		return errors.New("node_settings_version_conflict")
	}
	if request.Enabled && node.AgentWebsiteVersion < 2 {
		return errors.New("node_website_agent_update_required")
	}
	return nil
}

func SaveWebsite(parent context.Context, request WebsiteRequest, actor string) error {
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
	if err := db.First(&node, request.NodeID).Error; err != nil {
		return err
	}
	if err := validateWebsiteRequest(node, request); err != nil {
		return err
	}
	if node.Website == request.Enabled {
		return nil
	}
	if request.Enabled {
		if err := installWebsite(parent, node); err != nil {
			return err
		}
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&node, request.NodeID).Error; err != nil {
			return err
		}
		if err := validateWebsiteRequest(node, request); err != nil {
			return err
		}
		if err := tx.Model(&node).Update("website", request.Enabled).Error; err != nil {
			return err
		}
		if err := queueNodeStructure(tx, &node); err != nil {
			return err
		}
		if err := database.QueueNodeTasks(tx, []uint{node.Id}, "resources"); err != nil {
			return err
		}
		body, _ := json.Marshal(request)
		return tx.Create(&model.Changes{DateTime: time.Now().Unix(), Actor: actor, Key: "node-website", Action: "edit", Obj: body}).Error
	})
}

func installWebsite(parent context.Context, node model.Node) error {
	var domain model.NodeDomainBinding
	if err := database.GetDB().First(&domain, whereNodeID, node.Id).Error; err != nil || domain.FQDN == "" {
		return errors.New("node_website_domain_required")
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	client, install, err := managedTransport(ctx, node.Id)
	if err != nil || install.HostProtocol != 1 {
		return errHostAccessRequired
	}
	info, err := hostOperation(ctx, client, "info", struct{}{})
	var capability struct {
		Website int `json:"website"`
	}
	if err != nil || json.Unmarshal(info, &capability) != nil || capability.Website != 1 {
		return errHostAccessRequired
	}
	response, err := hostOperation(ctx, client, "website", struct{}{})
	var receipt struct {
		Installed bool `json:"installed"`
	}
	if err != nil || json.Unmarshal(response, &receipt) != nil || !receipt.Installed {
		return errors.New("node_website_install_failed")
	}
	return nil
}
