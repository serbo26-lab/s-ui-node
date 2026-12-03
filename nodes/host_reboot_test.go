package nodes

import (
	"errors"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestRebootChecksTheConfirmedTargetAndInstallation(t *testing.T) {
	node := model.Node{Id: 7, AgentProtocol: 2, AssignmentMode: model.NodeAssignmentWhole, TemplateTargetVersion: 1, ManagementGeneration: 3}
	install := model.NodeInstallation{Ready: true, HostProtocol: 1}
	request := NodeRebootRequest{NodeID: 7, Generation: 3, RequestKey: "fixture-reboot-0001"}
	requireNodeTestSuccess(t, validateNodeReboot(request, node, install))
	for _, edit := range []func(*NodeRebootRequest){
		func(r *NodeRebootRequest) { r.Generation-- },
		func(r *NodeRebootRequest) { r.NodeID++ },
		func(r *NodeRebootRequest) { r.RequestKey = "bad;command" },
	} {
		bad := request
		edit(&bad)
		if !errors.Is(validateNodeReboot(bad, node, install), errNodeRebootConflict) {
			t.Fatal("accepted a different reboot target")
		}
	}
	install.Ready = false
	if validateNodeReboot(request, node, install) == nil {
		t.Fatal("accepted an incomplete installation")
	}
	install.Ready, install.HostProtocol = true, 0
	if !errors.Is(validateNodeReboot(request, node, install), errHostAccessRequired) {
		t.Fatal("accepted an unrestricted host")
	}
	install.HostProtocol, install.RemovalState = 1, "removing"
	if validateNodeReboot(request, node, install) == nil {
		t.Fatal("accepted a retiring node")
	}
}
