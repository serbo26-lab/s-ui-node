package nodes

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodewebsite"
	"gorm.io/gorm"
)

type SaveConfigurationRequest struct {
	NodeID                  uint                    `json:"node_id"`
	ExpectedVersion         *uint64                 `json:"expected_version"`
	ExpectedTemplateVersion *uint64                 `json:"expected_template_version"`
	ExpectedGeneration      *uint64                 `json:"expected_generation"`
	ExpectedDigest          string                  `json:"expected_digest"`
	InboundIdentities       []ConfigurationIdentity `json:"inbound_identities"`
	Config                  json.RawMessage         `json:"config"`
}

// SaveConfiguration changes the canonical deployment and catalog authoring
// state in one transaction. Reconciliation remains the only runtime writer.
func SaveConfiguration(raw json.RawMessage, actor string) (NodeConfiguration, error) {
	var result NodeConfiguration
	request, err := parseConfigurationRequest(raw)
	if err != nil {
		return result, err
	}
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		var saveErr error
		result, saveErr = saveConfigurationTransaction(tx, request, actor)
		return saveErr
	})
	return result, err
}

func parseConfigurationRequest(raw json.RawMessage) (SaveConfigurationRequest, error) {
	var request SaveConfigurationRequest
	if len(raw) > nodeagent.MaxConfigurationBytes {
		return request, errors.New("node_configuration_too_large")
	}
	if err := decodeJSON(raw, &request, true); err != nil {
		return request, err
	}
	if request.NodeID == 0 {
		return request, errors.New("invalid_node_id")
	}
	if request.ExpectedVersion == nil || request.ExpectedTemplateVersion == nil || request.ExpectedGeneration == nil || request.ExpectedDigest == "" {
		return request, errors.New("node_configuration_version_conflict")
	}
	if jobRunning(request.NodeID) {
		return request, errors.New("node_job_running")
	}
	return request, nil
}

func configurationStateForSave(tx *gorm.DB, request SaveConfigurationRequest) (configurationState, error) {
	var node model.Node
	if err := tx.First(&node, request.NodeID).Error; err != nil {
		return configurationState{}, err
	}
	if node.SettingsVersion != *request.ExpectedVersion || node.TemplateTargetVersion != *request.ExpectedTemplateVersion || node.ManagementGeneration != *request.ExpectedGeneration {
		return configurationState{}, errors.New("node_configuration_version_conflict")
	}
	state, err := readConfiguration(tx, request.NodeID)
	if err != nil {
		return state, err
	}
	if state.view.AuthoringDigest != request.ExpectedDigest {
		return state, errors.New("node_configuration_version_conflict")
	}
	mutation, _ := json.Marshal(map[string]uint{"id": request.NodeID})
	if err := checkNodeMutation(tx, mutation); err != nil {
		return state, err
	}
	return state, validateConfigurationIdentities(state, request.InboundIdentities)
}

func configurationDocument(raw json.RawMessage) (map[string]interface{}, []interface{}, error) {
	config, err := objectJSON(raw)
	if err != nil {
		return nil, nil, err
	}
	if configurationAccess(config) {
		return nil, nil, errors.New("node_configuration_access_managed")
	}
	if _, present := config["node_website"]; present {
		return nil, nil, managedConfigurationError("/node_website")
	}
	inbounds, ok := config["inbounds"].([]interface{})
	if !ok || len(inbounds) > 32 {
		return nil, nil, errors.New("invalid_node_configuration_inbounds")
	}
	delete(config, "inbounds")
	if containsManagedConfiguration(config) {
		return nil, nil, errors.New("node_configuration_access_managed")
	}
	if err := nodewebsite.ValidateAuthoring(config); err != nil {
		return nil, nil, err
	}
	return config, inbounds, nil
}

func claimConfiguration(tx *gorm.DB, request SaveConfigurationRequest, node *model.Node) error {
	claimed := tx.Model(&model.Node{}).Where("id = ? AND settings_version = ? AND template_target_version = ? AND management_generation = ?", node.Id, *request.ExpectedVersion, *request.ExpectedTemplateVersion, *request.ExpectedGeneration).
		Update("settings_version", node.SettingsVersion+1)
	if claimed.Error != nil {
		return claimed.Error
	}
	if claimed.RowsAffected != 1 {
		return errors.New("node_configuration_version_conflict")
	}
	node.SettingsVersion++
	return nil
}

func saveConfigurationTransaction(tx *gorm.DB, request SaveConfigurationRequest, actor string) (NodeConfiguration, error) {
	var result NodeConfiguration
	state, err := configurationStateForSave(tx, request)
	if err != nil {
		return result, err
	}
	config, inbounds, err := configurationDocument(request.Config)
	if err != nil {
		return result, err
	}
	// Claim before creating identities, history or queue entries. Every later
	// validation failure rolls this claim back with the authoring transaction.
	node := state.node
	if err := claimConfiguration(tx, request, &node); err != nil {
		return result, err
	}
	spec, members, changed, tagChanges, err := saveConfigurationEntries(tx, state, inbounds)
	if err != nil {
		return result, err
	}
	remapConfigurationReferences(config, tagChanges)
	spec.Config, err = json.Marshal(config)
	if err != nil {
		return result, err
	}
	body, err := json.Marshal(spec)
	if err != nil {
		return result, err
	}
	spec, err = NormalizeSpec(body, &state.spec)
	if err != nil {
		return result, err
	}
	if err := writeConfigurationDeployment(tx, node, state.spec, spec, members, changed); err != nil {
		return result, err
	}
	if err := database.QueueNodeTasks(tx, []uint{node.Id}, "structure"); err != nil {
		return result, err
	}
	mutation, _ := json.Marshal(map[string]uint{"id": node.Id})
	if err := tx.Create(&model.Changes{DateTime: time.Now().Unix(), Actor: actor, Key: "nodes", Action: "configuration", Obj: mutation}).Error; err != nil {
		return result, err
	}
	fresh, err := readConfiguration(tx, node.Id)
	return fresh.view, err
}

func writeConfigurationDeployment(tx *gorm.DB, node model.Node, previous, spec TemplateSpec, members []uint, changed map[string]bool) error {
	var deployment model.NodeTemplate
	if err := tx.First(&deployment, node.TemplateId).Error; err != nil {
		return err
	}
	if deployment.Kind != deploymentTemplate || deployment.Scope != "private" || deployment.OwnerNodeId != node.Id {
		var err error
		deployment, err = createDeploymentTemplate(tx, node)
		if err != nil {
			return err
		}
	}
	if err := writeCatalogSelection(tx, &deployment, members, spec); err != nil {
		return err
	}
	if err := clearConfigurationOverrides(tx, node.Id, previous, spec, changed); err != nil {
		return err
	}
	updated := tx.Model(&model.Node{}).Where("id = ? AND settings_version = ? AND management_generation = ?", node.Id, node.SettingsVersion, node.ManagementGeneration).
		Updates(map[string]interface{}{"template_id": deployment.Id, "template_target_version": deployment.Version})
	if updated.Error != nil {
		return updated.Error
	}
	if updated.RowsAffected != 1 {
		return errors.New("node_configuration_version_conflict")
	}
	return nil
}

func clearConfigurationOverrides(tx *gorm.DB, id uint, previous, spec TemplateSpec, changed map[string]bool) error {
	for key := range changed {
		if err := tx.Where("node_id = ? AND connection_key = ? AND archived = ?", id, key, false).Delete(&model.NodeOverride{}).Error; err != nil {
			return err
		}
	}
	kept := map[string]bool{}
	for _, entry := range spec.Entries {
		kept[entry.Key] = true
	}
	for _, entry := range previous.Entries {
		if !kept[entry.Key] {
			if err := tx.Model(&model.NodeOverride{}).Where("node_id = ? AND connection_key = ?", id, entry.Key).Update("archived", true).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func validateConfigurationIdentities(state configurationState, values []ConfigurationIdentity) error {
	if len(values) != len(state.identities) {
		return errors.New("node_configuration_identity_conflict")
	}
	seen := map[string]bool{}
	for _, value := range values {
		expected, ok := state.identities[value.Tag]
		if !ok || seen[value.Tag] || expected != value {
			return errors.New("node_configuration_identity_conflict")
		}
		seen[value.Tag] = true
	}
	return nil
}

func configurationAccess(value interface{}) bool {
	switch v := value.(type) {
	case map[string]interface{}:
		for key, child := range v {
			if key == "users" || key == "uuid" {
				return true
			}
			if configurationAccess(child) {
				return true
			}
		}
	case []interface{}:
		for _, child := range v {
			if configurationAccess(child) {
				return true
			}
		}
	}
	return false
}
