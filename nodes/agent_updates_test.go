package nodes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

func manualUpdateFixture(t *testing.T) (*gorm.DB, model.Node, AgentUpdateRequest) {
	t.Helper()
	db, node, _ := fixture(t)
	node.AgentProtocol, node.TemplateTargetVersion, node.ControlEpoch = 2, 1, "fixture-update-epoch"
	node.AssignmentMode = model.NodeAssignmentWhole
	node.ManagementGeneration = 3
	requireNodeTestSuccess(t, db.Save(&node).Error)
	install := model.NodeInstallation{NodeId: node.Id, Architecture: "amd64", Ready: true, HostProtocol: 1}
	requireNodeTestSuccess(t, db.Create(&install).Error)
	folder := t.TempDir()
	t.Setenv("SUI_NODE_AGENT_DIR", folder)
	bundle := agentBundle{SingBox: nodeagent.SingBoxVersion(), Agents: map[string]string{}}
	for _, arch := range []string{"amd64", "arm64"} {
		body := []byte("fixture-only-agent-" + arch)
		sum := sha256.Sum256(body)
		digest := hex.EncodeToString(sum[:])
		bundle.Agents[arch] = digest
		file := filepath.Join(folder, "s-ui-node-linux-"+arch)
		requireNodeTestSuccess(t, os.WriteFile(file, body, 0600))
		requireNodeTestSuccess(t, os.WriteFile(file+".sha256", []byte(digest), 0600))
	}
	body, err := json.Marshal(bundle)
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, os.WriteFile(filepath.Join(folder, "manifest.json"), body, 0600))
	return db, node, AgentUpdateRequest{node.Id, "fixture-request-0001", node.ManagementGeneration, bundle.Agents["amd64"]}
}

func TestAgentUpdateRequiresExplicitDurableRequest(t *testing.T) {
	db, node, request := manualUpdateFixture(t)
	ids, err := dueNodeTasks(db, agentUpdateTask, time.Now().Unix())
	requireNodeTestSuccess(t, err)
	if len(ids) != 0 {
		t.Fatal("bundle change scheduled an unrequested update")
	}
	task, err := RequestAgentUpdate(request, "fixture-admin")
	requireNodeTestSuccess(t, err)
	operation := provisionOperationLock(node.Id)
	operation.Lock()
	again, err := RequestAgentUpdate(request, "fixture-admin")
	operation.Unlock()
	requireNodeTestSuccess(t, err)
	if again.Id != task.Id || again.Generation != task.Generation {
		t.Fatal("duplicate request replaced the intent")
	}
	var target agentUpdateTarget
	requireNodeTestSuccess(t, json.Unmarshal(task.Payload, &target))
	if target.Generation != node.ManagementGeneration || target.Epoch != node.ControlEpoch || target.Digest != request.Digest {
		t.Fatal("saved target lost its identity")
	}
	ids, err = dueNodeTasks(db, agentUpdateTask, time.Now().Unix())
	requireNodeTestSuccess(t, err)
	if len(ids) != 1 || ids[0] != node.Id {
		t.Fatal("saved request was not scheduled")
	}
	request.RequestKey = "fixture-request-0002"
	if _, err := RequestAgentUpdate(request, "fixture-admin"); !errors.Is(err, errAgentUpgradeWaiting) {
		t.Fatal("parallel update accepted", err)
	}
}

func TestAgentUpdateNeverReplacesRequestedBundleOnResume(t *testing.T) {
	db, node, request := manualUpdateFixture(t)
	_, err := RequestAgentUpdate(request, "fixture-admin")
	requireNodeTestSuccess(t, err)
	// The next panel has a different bundle, while the original intent survives.
	bundle, err := readAgentBundle()
	requireNodeTestSuccess(t, err)
	bundle.Agents["amd64"] = strings.Repeat("a", 64)
	body, err := json.Marshal(bundle)
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, os.WriteFile(filepath.Join(os.Getenv("SUI_NODE_AGENT_DIR"), "manifest.json"), body, 0600))
	if err := reconcileAgentUpdate(t.Context(), node.Id); !errors.Is(err, errAgentUpgradeBundle) {
		t.Fatal("replacement bundle used", err)
	}
	var task model.NodeTask
	requireNodeTestSuccess(t, db.Where("node_id = ? AND kind = ?", node.Id, agentUpdateTask).First(&task).Error)
	if task.State != "rejected" || task.LeaseUntil != 0 || task.LastError != errAgentUpgradeBundle.Error() {
		t.Fatal("update did not record the actual failure", task.State)
	}
	var target agentUpdateTarget
	requireNodeTestSuccess(t, json.Unmarshal(task.Payload, &target))
	if target.Digest != request.Digest {
		t.Fatal("persisted target was silently changed")
	}
}

func TestAgentUpdateRejectsOldHostAccessAndStaleGeneration(t *testing.T) {
	db, node, request := manualUpdateFixture(t)
	stale := request
	stale.Generation--
	if _, err := RequestAgentUpdate(stale, "fixture-admin"); !errors.Is(err, errAgentUpdateConflict) {
		t.Fatal("stale target accepted", err)
	}
	requireNodeTestSuccess(t, db.Model(&model.NodeInstallation{}).Where(whereNodeID, node.Id).Update("host_protocol", 0).Error)
	if _, err := RequestAgentUpdate(request, "fixture-admin"); !errors.Is(err, errHostAccessRequired) {
		t.Fatal("unrestricted SSH key accepted", err)
	}
	var count int64
	requireNodeTestSuccess(t, db.Model(&model.NodeTask{}).Where("kind = ?", agentUpdateTask).Count(&count).Error)
	if count != 0 {
		t.Fatal("invalid request left an executable intent")
	}
}
