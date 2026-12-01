package nodes

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodehost"
	"gorm.io/gorm"
)

const controlRenewBefore = 30 * 24 * time.Hour
const controlRenewRetry = time.Hour

func controlIdentityValid(node model.Node, install model.NodeInstallation, now time.Time) bool {
	block, _ := pem.Decode([]byte(node.ControlCA))
	if block == nil {
		return false
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !ca.IsCA || !ca.NotAfter.After(now.Add(controlRenewBefore)) {
		return false
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if !controlPairValid(node.ControlCertificate, node.ControlKey, roots, now, x509.ExtKeyUsageClientAuth, "") {
		return false
	}
	certificate, err := openSecret(install.ServerCertificate)
	if err != nil {
		return false
	}
	key, err := openSecret(install.ServerKey)
	return err == nil && controlPairValid(certificate, key, roots, now, x509.ExtKeyUsageServerAuth, "localhost")
}

func controlPairValid(certificate, key string, roots *x509.CertPool, now time.Time, usage x509.ExtKeyUsage, hostname string) bool {
	pair, err := tls.X509KeyPair([]byte(certificate), []byte(key))
	if err != nil || len(pair.Certificate) == 0 {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || !leaf.NotAfter.After(now.Add(controlRenewBefore)) {
		return false
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{usage}, DNSName: hostname})
	return err == nil
}

// Renewal uses the sealed job journal and the restricted certificate operation.
// It never re-runs the administrator installer or updates the agent executable.
func queueControlRenewal(node model.Node, install model.NodeInstallation, now time.Time) (model.NodeJob, bool, error) {
	if _, err := openSecret(install.PrivateKey); err != nil {
		return model.NodeJob{}, false, err
	}
	var previous model.NodeJob
	err := database.GetDB().Where("node_id = ? AND request_key LIKE ? AND updated > ?", node.Id, "control-renew-%", now.Add(-controlRenewRetry).Unix()).Order("updated DESC").First(&previous).Error
	if err == nil {
		return previous, false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return model.NodeJob{}, false, err
	}
	sum := sha256.Sum256([]byte(node.ControlCA + node.ControlCertificate + install.ServerCertificate))
	version := node.SettingsVersion
	request := ProvisionRequest{
		ModelVersion: 2, NodeId: node.Id, ExpectedVersion: &version,
		Name: node.Name, IP: install.IP, SSHPort: install.SSHPort, SSHUser: install.SSHUser, Action: "update",
		RequestKey: fmt.Sprintf("control-renew-%d-%x-%d-%d", node.Id, sum[:8], version, now.Unix()/int64(controlRenewRetry/time.Second)),
	}
	job, created, err := createLiveProvision(request, "ControlPKIRenewal")
	if err != nil || !created {
		return job, created, err
	}
	plan, err := loadLivePlan(job)
	if err != nil {
		return job, false, err
	}
	plan.ControlRenewal = true
	plan.Target.BootstrapID = install.BootstrapID
	err = saveLivePlan(&job, plan)
	return job, err == nil, err
}

func renewControlIdentities(ctx context.Context, now time.Time) {
	db := database.GetDB()
	var installations []model.NodeInstallation
	if db.Where("owner_id <> '' AND private_key <> '' AND ready = ? AND host_protocol = ?", true, 1).Order("node_id").Find(&installations).Error != nil {
		return
	}
	for _, install := range installations {
		if ctx.Err() != nil {
			return
		}
		var node model.Node
		if db.First(&node, install.NodeId).Error != nil || !managedNodeModel(node) || node.ControlEpoch == "" || jobRunning(node.Id) || controlIdentityValid(node, install, now) {
			continue
		}
		job, created, err := queueControlRenewal(node, install, now)
		if err == nil && created {
			provisionJobs.Store(node.Id, true)
			go runLiveProvision(job, "")
		}
	}
}

func controlRenewalLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		renewControlIdentities(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func executeControlRenewal(ctx context.Context, job *model.NodeJob, plan *liveProvisionPlan, node model.Node) error {
	if plan.Target.HostProtocol != 1 {
		return errHostAccessRequired
	}
	client, err := connectSSH(ctx, &plan.Target, "")
	if err != nil {
		return err
	}
	defer client.Close()
	if err = verifyHostHelper(ctx, client, plan.Target); err != nil {
		return err
	}
	if !plan.Committed {
		if err = prepareLiveControlIdentity(database.GetDB(), job.NodeId, node, plan); err != nil {
			return err
		}
		if err = stageLiveJob(job, *plan, "install"); err != nil {
			return err
		}
		cert, err := openSecret(plan.Target.ServerCertificate)
		if err != nil {
			return err
		}
		key, err := openSecret(plan.Target.ServerKey)
		if err != nil {
			return err
		}
		if _, err = hostOperation(ctx, client, "control-certificate", nodehost.CertificateRequest{CA: plan.Control.CA, Certificate: cert, Key: key}); err != nil {
			return err
		}
		if err = commitControlRenewal(job, plan); err != nil {
			return err
		}
	}
	if err = stageLiveJob(job, *plan, "verify"); err != nil {
		return err
	}
	status, err := readInstalledIdentity(ctx, client, *plan)
	if err != nil {
		return err
	}
	if status.Epoch != node.ControlEpoch || status.SingBoxVersion != node.SingBoxVersion || status.AgentDigest != node.AgentDigest {
		return errors.New("agent_bootstrap_identity_mismatch")
	}
	return nil

}

// The helper's successful delivery receipt makes the new credentials durable
// before probing HTTP. A transient probe failure must not strand the controller
// with credentials that the server no longer accepts.
func commitControlRenewal(job *model.NodeJob, plan *liveProvisionPlan) error {
	committed := *plan
	committed.Committed = true
	committed.ExpectedGeneration++
	sealed, err := encodeLivePlan(committed)
	if err != nil {
		return err
	}
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.Node{}).Where("id = ? AND management_generation = ?", job.NodeId, plan.ExpectedGeneration).Updates(map[string]interface{}{
			"control_ca": plan.Control.CA, "control_certificate": plan.Control.Certificate, "control_key": plan.Control.Key, "management_generation": committed.ExpectedGeneration,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("management_target_changed")
		}
		result = tx.Model(&model.NodeInstallation{}).Where("node_id = ? AND owner_id = ? AND removal_state = ?", job.NodeId, plan.Target.OwnerID, "").Updates(map[string]interface{}{"server_certificate": plan.Target.ServerCertificate, "server_key": plan.Target.ServerKey})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("management_target_changed")
		}
		return tx.Model(job).Update("plan", sealed).Error
	})
	if err == nil {
		invalidateNodeControl(job.NodeId)
		*plan = committed
		job.Plan = sealed
	}
	return err
}
