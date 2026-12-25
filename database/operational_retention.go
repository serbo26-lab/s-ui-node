package database

import (
	"time"

	"gorm.io/gorm"
)

const operationalHistoryDays = 30
const operationalHistoryBatch = 500

// PruneOperationalHistory removes only old superseded material belonging to
// recently observed, fully reconciled nodes. Keep recent recovery versions
// regardless of age, and all unresolved, desired, applied or restoring state.
// Template history and provisioning request identities are not diagnostic logs.
func PruneOperationalHistory(db *gorm.DB, now time.Time) error {
	cutoff := now.AddDate(0, 0, -operationalHistoryDays).Unix()
	recent := now.Add(-24 * time.Hour).Unix()
	if err := pruneDeployments(db, cutoff, recent); err != nil {
		return err
	}
	return pruneCertificateVersions(db, cutoff, recent)
}

func pruneDeployments(db *gorm.DB, cutoff, recent int64) error {
	return pruneOperationalRows(db, `DELETE FROM node_deployments
		WHERE (node_id, revision) IN (
			SELECT d.node_id, d.revision FROM node_deployments d JOIN nodes n ON n.id=d.node_id
			WHERE d.created < ? AND n.last_seen >= ?
				AND n.agent_running AND n.rejected_revision=0
				AND n.applied_revision > 0 AND n.applied_revision=n.desired_revision
				AND d.revision < n.applied_revision
				AND NOT n.restore_access_pending AND NOT n.restore_publication_pending
				AND NOT n.restore_certificate_pending
				AND NOT EXISTS (SELECT 1 FROM node_jobs j WHERE j.node_id=n.id
					AND j.state IN ('queued','running','interrupted'))
				AND NOT EXISTS (SELECT 1 FROM node_tasks t WHERE t.node_id=n.id
					AND t.kind='structure' AND (t.state<>'done' OR t.lease_until>0))
				AND d.revision NOT IN (SELECT revision FROM node_deployments
					WHERE node_id=n.id ORDER BY revision DESC LIMIT 20)
			ORDER BY d.node_id, d.revision LIMIT ?
		)`, cutoff, recent)
}

func pruneCertificateVersions(db *gorm.DB, cutoff, recent int64) error {
	return pruneOperationalRows(db, `DELETE FROM node_certificate_versions
		WHERE (node_id, version) IN (
			SELECT v.node_id, v.version FROM node_certificate_versions v
			JOIN node_certificate_bindings b ON b.node_id=v.node_id JOIN nodes n ON n.id=v.node_id
			WHERE v.created < ? AND n.last_seen >= ?
				AND n.agent_running AND n.rejected_revision=0
				AND n.applied_revision > 0 AND n.applied_revision=n.desired_revision
				AND b.state='installed' AND b.applied_revision > 0 AND b.applied_revision=b.desired_revision
				AND NOT b.renew_requested AND v.version < b.current_version
				AND NOT n.restore_access_pending AND NOT n.restore_publication_pending
				AND NOT n.restore_certificate_pending
				AND NOT EXISTS (SELECT 1 FROM node_jobs j WHERE j.node_id=n.id
					AND j.state IN ('queued','running','interrupted'))
				AND NOT EXISTS (SELECT 1 FROM node_tasks t WHERE t.node_id=n.id
					AND t.kind='resources' AND (t.state<>'done' OR t.lease_until>0))
				AND v.version NOT IN (SELECT version FROM node_certificate_versions
					WHERE node_id=n.id ORDER BY version DESC LIMIT 3)
			ORDER BY v.node_id, v.version LIMIT ?
		)`, cutoff, recent)
}

func pruneOperationalRows(db *gorm.DB, query string, cutoff, recent int64) error {
	for {
		result := db.Exec(query, cutoff, recent, operationalHistoryBatch)
		if result.Error != nil || result.RowsAffected < operationalHistoryBatch {
			return result.Error
		}
	}
}
