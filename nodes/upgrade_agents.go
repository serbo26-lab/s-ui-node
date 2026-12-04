package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodehost"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
)

var agentDigestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var activeAgentUpgrades sync.Map

func agentUpgradeRunning(id uint) bool {
	_, active := activeAgentUpgrades.Load(id)
	return active
}

type agentBundle struct {
	Hosts   map[string]string `json:"hosts"`
	SingBox string            `json:"sing_box_version"`
	Agents  map[string]string `json:"agents"`
}

func readAgentBundle() (agentBundle, error) {
	folder, err := agentArtifactsDirectory()
	if err != nil {
		return agentBundle{}, err
	}
	bundle, err := loadAgentBundle(folder)
	if err == nil && bundle.SingBox != nodeagent.SingBoxVersion() {
		return bundle, errors.New("agent bundle does not match the panel sing-box")
	}
	return bundle, err
}

func loadAgentBundle(folder string) (agentBundle, error) {
	var bundle agentBundle
	body, err := os.ReadFile(filepath.Join(folder, "manifest.json"))
	if err != nil {
		return bundle, err
	}
	if json.Unmarshal(body, &bundle) != nil || bundle.SingBox == "" ||
		!agentDigestPattern.MatchString(bundle.Agents["amd64"]) || !agentDigestPattern.MatchString(bundle.Agents["arm64"]) {
		return bundle, errors.New("invalid agent bundle manifest")
	}
	return bundle, nil
}

func upgradeManagedAgent(parent context.Context, id uint, bundle agentBundle, target agentUpdateTarget) error {
	lock, _ := nodeLocks.LoadOrStore(id, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	if err := parent.Err(); err != nil {
		return err
	}
	operation := provisionOperationLock(id)
	if !operation.TryLock() {
		return errAgentUpgradeWaiting
	}
	defer operation.Unlock()
	if jobRunning(id) {
		return errAgentUpgradeWaiting
	}
	activeAgentUpgrades.Store(id, true)
	defer activeAgentUpgrades.Delete(id)
	db := database.GetDB()
	var node model.Node
	if err := db.First(&node, id).Error; err != nil {
		return err
	}
	if !managedNodeModel(node) || node.ControlEpoch != target.Epoch || node.ManagementGeneration != target.Generation {
		return errAgentUpdateConflict
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()
	ssh, install, err := managedTransport(ctx, id)
	if errors.Is(err, errHostAccessRequired) {
		return err
	}
	if err != nil {
		return errAgentUpgradeWaiting
	}
	if install.HostProtocol != 1 {
		return errHostAccessRequired
	}
	if install.Architecture != target.Architecture || install.OwnerID == "" || !install.Ready {
		return errAgentUpdateConflict
	}
	return performManagedAgentUpgrade(ctx, node, ssh, install, bundle, target)
}

func confirmAgentUpgrade(db *gorm.DB, node model.Node, status nodeagent.StatusV2) error {
	result := db.Model(&model.Node{}).Where("id = ? AND management_generation = ? AND control_epoch = ?", node.Id, node.ManagementGeneration, node.ControlEpoch).
		Updates(map[string]interface{}{"agent_digest": status.AgentDigest, "sing_box_version": status.SingBoxVersion, "agent_extended_inbounds": status.ExtendedInbounds, "agent_proxy_inbounds": status.ProxyInbounds, "agent_address_pool_version": status.AddressPoolVersion, "agent_website_version": status.WebsiteVersion})
	if result.Error == nil && result.RowsAffected == 0 {
		return errAgentUpdateConflict
	}
	return result.Error
}

func performManagedAgentUpgrade(ctx context.Context, node model.Node, client *ssh.Client, install *model.NodeInstallation, bundle agentBundle, target agentUpdateTarget) error {
	confirm := func(status nodeagent.StatusV2) error { return confirmAgentUpgrade(database.GetDB(), node, status) }
	call := func(ctx context.Context, action, digest string) ([]byte, error) {
		return hostOperation(ctx, client, "upgrade", nodehost.UpgradeRequest{Action: action, Digest: digest})
	}
	path, digest, err := prepareAgentUpgradeArtifact(ctx, install, bundle, call)
	if err != nil {
		return err
	}
	if digest != target.Digest {
		return errAgentUpdateConflict
	}
	control, closeControl, err := controlClient(ctx, node)
	if err != nil {
		return errAgentUpgradeWaiting
	}
	defer closeControl()
	before, err := getStatusV2(ctx, control, node)
	if err != nil || !before.Running || before.BootstrapPending {
		return errAgentUpgradeWaiting
	}
	if before.SingBoxVersion == bundle.SingBox && before.AgentDigest == digest {
		return confirm(before)
	}
	if err := uploadManagedAgent(ctx, client, path, digest); err != nil {
		return errAgentUpdateFailed
	}
	activate, stop := context.WithTimeout(ctx, 55*time.Second)
	defer stop()
	if after, confirmed := activateAgentUpgrade(activate, control, node, bundle.SingBox, digest, before, call); confirmed {
		return confirm(after)
	}
	// The helper's independent deadline restores the working binary after a crash.
	rollback, done := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
	defer done()
	if _, err := call(rollback, "rollback", digest); err != nil {
		return errAgentUpgradeWaiting
	}
	return errAgentUpdateFailed
}

func matchesAgentUpgrade(before, after nodeagent.StatusV2, version, digest string) bool {
	return after.Running && !after.BootstrapPending && before.Epoch == after.Epoch && before.NodeID == after.NodeID &&
		after.SingBoxVersion == version && after.AgentDigest == digest && before.SpecRevision == after.SpecRevision &&
		before.SpecDigest == after.SpecDigest && after.AccessRevision >= before.AccessRevision &&
		after.AccessRevision == after.AppliedAccessRevision && after.AccessDigest == after.AppliedAccessDigest &&
		(after.AccessRevision > before.AccessRevision || after.AccessDigest == before.AccessDigest)
}

func activateAgentUpgrade(ctx context.Context, control *http.Client, node model.Node, version, digest string, before nodeagent.StatusV2, call func(context.Context, string, string) ([]byte, error)) (nodeagent.StatusV2, bool) {
	if _, err := call(ctx, "activate", digest); err == nil {
		for ctx.Err() == nil {
			after, err := getStatusV2(ctx, control, node)
			if err == nil && matchesAgentUpgrade(before, after, version, digest) {
				if _, err := call(ctx, "confirm", digest); err == nil {
					return after, true
				}
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
	return nodeagent.StatusV2{}, false
}

var (
	errAgentUpgradeWaiting = errors.New("agent_upgrade_waiting")
	errAgentUpgradeBundle  = errors.New("agent_upgrade_bundle_unavailable")
)

func prepareAgentUpgradeArtifact(ctx context.Context, install *model.NodeInstallation, bundle agentBundle, call func(context.Context, string, string) ([]byte, error)) (string, string, error) {
	body, err := call(ctx, "inspect", "")
	var result struct {
		Architecture string `json:"arch"`
		Pending      bool   `json:"pending"`
	}
	if err != nil || json.Unmarshal(body, &result) != nil || result.Pending {
		return "", "", errAgentUpgradeWaiting
	}
	path, digest, err := agentArtifact(result.Architecture)
	if err != nil || digest != bundle.Agents[result.Architecture] {
		return "", "", errAgentUpgradeBundle
	}
	if install.Architecture != result.Architecture {
		return "", "", errAgentUpdateConflict
	}
	return path, digest, nil
}
