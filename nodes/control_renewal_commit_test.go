package nodes

import (
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestControlRenewalCommitsCredentialsWithoutResettingVPNState(t *testing.T) {
	db, node, _ := fixture(t)
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	node.AgentDigest = "fixture-agent-digest"
	node.ControlEpoch = "fixture-epoch"
	node.SingBoxVersion = "fixture-core"
	node.ManagementGeneration = 3
	node.DesiredRevision = 7
	node.AppliedRevision = 7
	requireNodeTestSuccess(t, db.Save(&node).Error)
	install := model.NodeInstallation{NodeId: node.Id, OwnerID: strings.Repeat("a", 32), BootstrapID: "fixture-bootstrap-0001", Ready: true}
	requireNodeTestSuccess(t, newControlIdentity(&node, &install))
	requireNodeTestSuccess(t, db.Create(&install).Error)
	job := model.NodeJob{Id: "fixture-renewal-job", NodeId: node.Id, State: "running"}
	requireNodeTestSuccess(t, db.Create(&job).Error)
	plan := liveProvisionPlan{Version: 1, ControlRenewal: true, Target: install, ExpectedGeneration: 3, Control: ControlTLS{node.ControlCA, node.ControlCertificate, node.ControlKey}}
	requireNodeTestSuccess(t, commitControlRenewal(&job, &plan))
	if !plan.Committed || plan.ExpectedGeneration != 4 {
		t.Fatal("renewal receipt not committed")
	}
	var current model.Node
	requireNodeTestSuccess(t, db.First(&current, node.Id).Error)
	if current.ControlCA != plan.Control.CA || current.ManagementGeneration != 4 {
		t.Fatal("new identity not durable before HTTP verification")
	}
	if current.ControlEpoch != node.ControlEpoch || current.AgentDigest != node.AgentDigest || current.AppliedRevision != 7 || current.DesiredRevision != 7 || current.SingBoxVersion != node.SingBoxVersion {
		t.Fatal("renewal reset VPN deployment")
	}
	stored, err := loadLivePlan(job)
	requireNodeTestSuccess(t, err)
	if !stored.Committed || stored.Target.BootstrapID != install.BootstrapID {
		t.Fatal("renewal cannot resume after restart")
	}
}
