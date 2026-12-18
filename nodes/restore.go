package nodes

import (
	"encoding/json"
	"errors"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

func validateAccessCheckpoint(state model.NodeAccessState, status nodeagent.StatusV2) error {
	if status.AccessRevision > state.DesiredRevision {
		return errors.New("access_state_rollback_detected")
	}
	if state.DesiredRevision > 0 && status.AccessRevision == state.DesiredRevision {
		var planned nodeagent.AccessSnapshot
		if json.Unmarshal(state.DesiredSnapshot, &planned) != nil || planned.Digest() != status.AccessDigest {
			return errors.New("access_state_rollback_or_conflict_detected")
		}
	}
	return nil
}

func finishAccessRestore(tx *gorm.DB, node model.Node) error {
	if !node.RestoreAccessPending {
		return nil
	}
	// Consume the one-shot rebase permission in the same transaction that
	// records the new intent. Public links still need a separate confirmation.
	return tx.Model(&node).Updates(map[string]any{
		"restore_access_pending": false, "restore_publication_pending": true,
	}).Error
}

func restoredCertificateCheckpoint(tx *gorm.DB, node model.Node, current *model.NodeCertificateBinding, remote *nodeagent.CertificateResourceStatus) (bool, error) {
	var registered model.Node
	if err := tx.First(&registered, node.Id).Error; err != nil {
		return false, err
	}
	if registered.ControlEpoch != node.ControlEpoch || registered.ManagementGeneration != node.ManagementGeneration || registered.Address != node.Address {
		return false, errors.New("certificate_target_changed")
	}
	if !registered.RestoreCertificatePending {
		return false, validateRemoteCertificateRevision(*current, remote)
	}
	if remote != nil {
		current.DesiredRevision = max(current.DesiredRevision, remote.Revision)
	}
	return true, nil
}

// confirmRestoredPublication only trusts a status from the authenticated agent
// that matches both applied snapshots. An archived ACK, a successful GET or
// a prepared access revision alone cannot authorize restored subscriptions.
func confirmRestoredPublication(tx *gorm.DB, node model.Node, status nodeagent.StatusV2) error {
	if !node.RestorePublicationPending || node.RestoreAccessPending || !status.Running || status.BootstrapPending {
		return nil
	}
	if status.Protocol != nodeagent.ProtocolV2 || status.NodeID != uint64(node.Id) || status.Epoch != node.ControlEpoch {
		return nil
	}
	if status.SpecRevision == 0 || node.AppliedRevision != status.SpecRevision {
		return nil
	}
	var snapshot Snapshot
	if json.Unmarshal(node.AppliedSnapshot, &snapshot) != nil || snapshot.Deployment.Revision != status.SpecRevision {
		return nil
	}
	spec := nodeagent.Structure{NodeID: status.NodeID, Epoch: status.Epoch, Revision: status.SpecRevision, Config: snapshot.Deployment.Config}
	if status.SpecDigest != spec.Digest() || status.AppliedAccessRevision == 0 || status.AccessRevision != status.AppliedAccessRevision || status.AccessDigest != status.AppliedAccessDigest {
		return nil
	}
	// Exclude a delayed response for a superseded ACL.
	var access model.NodeAccessState
	if err := tx.First(&access, whereNodeID, node.Id).Error; err != nil {
		return err
	}
	if access.AppliedRevision != status.AppliedAccessRevision || access.DesiredRevision != status.AccessRevision || access.AppliedDigest != status.AppliedAccessDigest {
		return nil
	}
	return tx.Model(&node).Update("restore_publication_pending", false).Error
}
