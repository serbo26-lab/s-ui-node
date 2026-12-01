package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/gofrs/uuid/v5"
	"gorm.io/gorm"
)

const agentUpdateTask = "agent-update"

var updateRequestKey = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,96}$`)
var errAgentUpdateConflict = errors.New("agent_update_conflict")
var errAgentUpdateFailed = errors.New("agent_update_failed")

type AgentUpdateRequest struct {
	NodeID     uint   `json:"node_id"`
	RequestKey string `json:"request_key"`
	Generation uint64 `json:"expected_generation"`
	Digest     string `json:"target_digest"`
}

type agentUpdateTarget struct {
	Generation   uint64 `json:"generation"`
	Epoch        string `json:"epoch"`
	Architecture string `json:"architecture"`
	Digest       string `json:"digest"`
	Version      string `json:"version"`
}

type agentUpdateOffer struct {
	NodeID         uint   `json:"node_id"`
	Generation     uint64 `json:"expected_generation"`
	Digest         string `json:"target_digest,omitempty"`
	Version        string `json:"version,omitempty"`
	Available      bool   `json:"available"`
	AccessRequired bool   `json:"access_required"`
	State          string `json:"state,omitempty"`
	LastError      string `json:"last_error,omitempty"`
}

// RequestAgentUpdate saves the administrator's exact target before any remote work.
func RequestAgentUpdate(request AgentUpdateRequest, actor string) (model.NodeTask, error) {
	var task model.NodeTask
	if request.NodeID == 0 || !updateRequestKey.MatchString(request.RequestKey) || !agentDigestPattern.MatchString(request.Digest) {
		return task, errAgentUpdateConflict
	}
	found := database.GetDB().Where("node_id = ? AND kind = ? AND request_key = ?", request.NodeID, agentUpdateTask, request.RequestKey).Find(&task)
	if found.Error != nil {
		return task, found.Error
	}
	if found.RowsAffected > 0 {
		var target agentUpdateTarget
		if json.Unmarshal(task.Payload, &target) != nil || target.Generation != request.Generation || target.Digest != request.Digest {
			return task, errAgentUpdateConflict
		}
		return task, nil
	}
	bundle, err := readAgentBundle()
	if err != nil {
		return task, errAgentUpgradeBundle
	}
	operation := provisionOperationLock(request.NodeID)
	if !operation.TryLock() {
		return task, errAgentUpgradeWaiting
	}
	defer operation.Unlock()
	db := database.GetDB()
	err = db.Transaction(func(tx *gorm.DB) error {
		return saveAgentUpdateIntent(tx, request, bundle, actor, &task)
	})
	return task, err
}

func agentUpdateHost(tx *gorm.DB, id uint) (model.Node, model.NodeInstallation, error) {
	var node model.Node
	var install model.NodeInstallation
	if err := tx.First(&node, id).Error; err != nil {
		return node, install, err
	}
	if err := tx.First(&install, whereNodeID, id).Error; err != nil {
		return node, install, err
	}
	if !managedNodeModel(node) || install.RemovalState != "" || jobRunning(id) || !install.Ready {
		return node, install, errAgentUpgradeWaiting
	}
	if install.HostProtocol != 1 {
		return node, install, errHostAccessRequired
	}
	return node, install, nil
}

func saveAgentUpdateIntent(tx *gorm.DB, request AgentUpdateRequest, bundle agentBundle, actor string, task *model.NodeTask) error {

	node, install, err := agentUpdateHost(tx, request.NodeID)
	if err != nil {
		return err
	}
	found := tx.Where("node_id = ? AND kind = ?", node.Id, agentUpdateTask).Find(task)
	if found.Error != nil {
		return found.Error
	}
	target := agentUpdateTarget{request.Generation, node.ControlEpoch, install.Architecture, request.Digest, bundle.SingBox}
	body, err := json.Marshal(target)
	if err != nil {
		return err
	}
	if found.RowsAffected > 0 && task.RequestKey == request.RequestKey {
		if string(task.Payload) != string(body) {
			return errAgentUpdateConflict
		}
		return nil
	}
	if request.Generation != node.ManagementGeneration || node.ControlEpoch == "" || bundle.Agents[install.Architecture] != request.Digest {
		return errAgentUpdateConflict
	}
	if found.RowsAffected > 0 && task.State != "done" && task.State != "rejected" {
		return errAgentUpgradeWaiting
	}
	if _, digest, err := agentArtifact(install.Architecture); err != nil || digest != request.Digest {
		return errAgentUpgradeBundle
	}
	task.NodeId, task.Kind, task.RequestKey, task.Payload = node.Id, agentUpdateTask, request.RequestKey, body
	task.Generation++
	task.State, task.LastError, task.LeaseToken = "queued", "", ""
	task.Attempts, task.NextAttempt, task.LeaseUntil = 0, 0, 0
	if err := tx.Save(task).Error; err != nil {
		return err
	}
	return tx.Create(&model.Changes{DateTime: time.Now().Unix(), Actor: actor, Key: "node-agent-update", Action: "update", Obj: body}).Error
}

func agentUpdateOffers(db *gorm.DB, nodes []model.Node, installs []model.NodeInstallation) ([]agentUpdateOffer, error) {
	var tasks []model.NodeTask
	if err := db.Where("kind = ?", agentUpdateTask).Find(&tasks).Error; err != nil {
		return nil, err
	}
	byTask := map[uint]model.NodeTask{}
	byInstall := map[uint]model.NodeInstallation{}
	for _, task := range tasks {
		byTask[task.NodeId] = task
	}
	for _, install := range installs {
		byInstall[install.NodeId] = install
	}
	bundle, bundleErr := readAgentBundle()
	offers := make([]agentUpdateOffer, 0, len(nodes))
	for _, node := range nodes {
		install := byInstall[node.Id]
		offer := agentUpdateOffer{NodeID: node.Id, Generation: node.ManagementGeneration, AccessRequired: install.HostProtocol != 1}
		if bundleErr == nil {
			offer.Digest, offer.Version = bundle.Agents[install.Architecture], bundle.SingBox
			offer.Available = offer.Digest != "" && node.AgentDigest != offer.Digest && install.Ready && install.RemovalState == "" && !offer.AccessRequired
		} else {
			offer.LastError = errAgentUpgradeBundle.Error()
		}
		if task, ok := byTask[node.Id]; ok {
			offer.State = task.State
			if task.LastError != "" {
				offer.LastError = task.LastError
			}
		}
		offers = append(offers, offer)
	}
	return offers, nil
}

func reconcileAgentUpdate(ctx context.Context, id uint) error {
	db := database.GetDB()
	var task model.NodeTask
	now := time.Now().Unix()
	if err := db.Where("node_id = ? AND kind = ?", id, agentUpdateTask).First(&task).Error; err != nil {
		return err
	}
	if task.RequestKey == "" || task.State == "done" || task.State == "rejected" || task.NextAttempt > now || task.LeaseUntil >= now {
		return nil
	}
	token, err := uuid.NewV4()
	if err != nil {
		return err
	}
	claim := db.Model(&model.NodeTask{}).Where("id = ? AND generation = ? AND lease_until < ?", task.Id, task.Generation, now).
		Updates(map[string]interface{}{"lease_token": token.String(), "lease_until": now + 240, "state": "running"})
	if claim.Error != nil || claim.RowsAffected == 0 {
		return claim.Error
	}
	var target agentUpdateTarget
	if json.Unmarshal(task.Payload, &target) != nil {
		err = errAgentUpdateConflict
	} else {
		err = runRequestedAgentUpdate(ctx, id, target)
	}
	state, code, next := "done", "", int64(0)
	if err != nil {
		state, code = "rejected", agentUpdateErrorCode(err)
		if errors.Is(err, errAgentUpgradeWaiting) || errors.Is(err, context.Canceled) {
			state, next = "waiting", time.Now().Unix()+min(int64(15)<<min(task.Attempts, 4), 240)
		}
	}
	finish := db.Model(&model.NodeTask{}).Where("id = ? AND generation = ? AND lease_token = ?", task.Id, task.Generation, token.String()).
		Updates(map[string]interface{}{"state": state, "last_error": code, "next_attempt": next, "attempts": task.Attempts + 1, "lease_token": "", "lease_until": 0})
	return errors.Join(err, finish.Error)
}

func runRequestedAgentUpdate(ctx context.Context, id uint, target agentUpdateTarget) error {
	bundle, err := readAgentBundle()
	if err != nil || bundle.SingBox != target.Version || bundle.Agents[target.Architecture] != target.Digest || target.Digest == "" {
		return errAgentUpgradeBundle
	}
	return upgradeManagedAgent(ctx, id, bundle, target)
}

func agentUpdateErrorCode(err error) string {
	for _, known := range []error{errAgentUpgradeWaiting, errAgentUpgradeBundle, errHostAccessRequired, errAgentUpdateConflict} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return errAgentUpdateFailed.Error()
}
