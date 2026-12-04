package nodes

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
)

func TestStoppedCoreConfirmsEmptyFirewallPolicy(t *testing.T) {
	for _, revision := range []uint64{0, 7} {
		t.Run(fmt.Sprint(revision), func(t *testing.T) {
			db, node, _ := fixture(t)
			install := model.NodeInstallation{NodeId: node.Id, OwnerID: "0123456789abcdef0123456789abcdef", BootstrapID: "fixture-bootstrap", PrivateKey: "fixture-key"}
			requireNodeTestSuccess(t, db.Create(&install).Error)
			closed := Snapshot{Deployment: structureSnapshot{Revision: revision, Config: json.RawMessage(`{}`)}}
			fingerprint, err := snapshotFingerprint(closed)
			requireNodeTestSuccess(t, err)
			name, err := firewallOwnerName(node.Id, install.OwnerID)
			requireNodeTestSuccess(t, err)
			receipt := fmt.Sprintf("%s/%s/%d/%s/%s", name, install.BootstrapID, node.ManagementGeneration, node.ControlEpoch, fingerprint)
			firewallReceipts.Store(node.Id, receipt)
			t.Cleanup(func() { firewallReceipts.Delete(node.Id) })
			requireNodeTestSuccess(t, confirmNodeFirewall(t.Context(), db, node, nodeagent.StatusV2{SpecRevision: revision}))
		})
	}
}
