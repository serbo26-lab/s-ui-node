package nodes

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodewebsite"
)

func TestWebsitePublicationUsesNodeDomainWithoutPrivatePorts(t *testing.T) {
	in := model.NodeInbound{Type: "trojan", ClientTLS: json.RawMessage(`{"server_name":"other.example.com","insecure":true}`),
		ClientOptions: json.RawMessage(`{"addresses":[{"server":"other.example.com","server_port":8443}]}`)}
	options := map[string]any{"type": "trojan", "listen_port": 443, "tls": map[string]any{"enabled": true, "server_name": "other.example.com"}}
	settings := nodewebsite.Settings{Domain: "node.example.com", CertificatePath: "managed:primary", KeyPath: "managed:primary"}
	if err := publishWebsiteInbound(&in, options, settings); err != nil {
		t.Fatal(err)
	}
	var client, publication map[string]any
	_ = json.Unmarshal(in.ClientTLS, &client)
	_ = json.Unmarshal(in.ClientOptions, &publication)
	if client["server_name"] != settings.Domain || client["insecure"] != nil || publication["addresses"] != nil || options["listen_port"] != 443 {
		t.Fatal("website public projection did not preserve the node endpoint")
	}
	tls := options["tls"].(map[string]any)
	if tls["certificate_path"] != settings.CertificatePath || tls["server_name"] != settings.Domain {
		t.Fatal("website certificate and SNI do not belong to this node")
	}
}

func TestWebsiteRequestFencesStaleNodeAndOldAgent(t *testing.T) {
	node := model.Node{Id: 7, AssignmentMode: model.NodeAssignmentWhole, AgentProtocol: 2,
		TemplateTargetVersion: 1, SettingsVersion: 3, ManagementGeneration: 2, AgentWebsiteVersion: 2}
	request := WebsiteRequest{NodeID: 7, ExpectedVersion: 3, ExpectedGeneration: 2, Enabled: true}
	if err := validateWebsiteRequest(node, request); err != nil {
		t.Fatal(err)
	}
	request.ExpectedGeneration++
	if validateWebsiteRequest(node, request) == nil {
		t.Fatal("accepted an obsolete management generation")
	}
	request.ExpectedGeneration--
	node.AgentWebsiteVersion = 1
	if validateWebsiteRequest(node, request) == nil {
		t.Fatal("website was enabled on an incompatible agent")
	}
}
