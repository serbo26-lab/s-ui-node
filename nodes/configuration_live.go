package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
)

// ReadLiveConfiguration does not reconcile, refresh resources, record health or
// update traffic. Reading the runtime is an authenticated observation only.
func ReadLiveConfiguration(parent context.Context, id uint) (nodeagent.ConfigurationSnapshot, error) {
	var result nodeagent.ConfigurationSnapshot
	db := database.GetDB()
	var node model.Node
	if err := db.First(&node, id).Error; err != nil {
		return result, err
	}
	if !managedNodeModel(node) {
		return result, errors.New("unsupported_node_model")
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	client, closeClient, err := controlClient(ctx, node)
	if err != nil {
		return result, err
	}
	defer closeClient()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, node.Address+"/v2/configuration", nil)
	if err != nil {
		return result, err
	}
	response, err := client.Do(request)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	result, err = decodeLiveConfiguration(response)
	if err != nil {
		return result, err
	}
	if err := validateLiveConfiguration(result, node); err != nil {
		return nodeagent.ConfigurationSnapshot{}, err
	}
	var current model.Node
	if err := db.Select("id", "address", "management_generation", "control_epoch").First(&current, id).Error; err != nil {
		return result, err
	}
	if current.ManagementGeneration != node.ManagementGeneration || current.Address != node.Address || current.ControlEpoch != node.ControlEpoch {
		return nodeagent.ConfigurationSnapshot{}, errors.New("management_target_changed")
	}
	return result, nil
}

func decodeLiveConfiguration(response *http.Response) (nodeagent.ConfigurationSnapshot, error) {
	var result nodeagent.ConfigurationSnapshot
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusNotImplemented {
		return result, errors.New("node_runtime_configuration_upgrade_required")
	}
	if response.StatusCode != http.StatusOK {
		return result, errors.New("node_runtime_configuration_unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, nodeagent.MaxConfigurationBytes+(64<<10)+1))
	if err != nil {
		return result, err
	}
	if len(body) > nodeagent.MaxConfigurationBytes+(64<<10) {
		return result, errors.New("node_configuration_too_large")
	}
	if err := decodeJSON(body, &result, true); err != nil {
		return result, errors.New("invalid_runtime_configuration")
	}
	return result, nil
}

func validateLiveConfiguration(result nodeagent.ConfigurationSnapshot, node model.Node) error {
	if result.NodeID != uint64(node.Id) || result.Epoch == "" || (node.ControlEpoch != "" && result.Epoch != node.ControlEpoch) {
		return errors.New("v2_identity_mismatch")
	}
	if len(result.Config) > nodeagent.MaxConfigurationBytes || !json.Valid(result.Config) {
		return errors.New("invalid_runtime_configuration")
	}
	return nil
}
