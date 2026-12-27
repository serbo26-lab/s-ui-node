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

func TestSharedWebsiteShadowTLSRemainsSelectable(t *testing.T) {
	settings := nodewebsite.Settings{Domain: "node.example.com", CertificatePath: "managed:primary", KeyPath: "managed:primary"}
	in := model.NodeInbound{Id: 8, NodeId: 1, Type: "shadowtls", ConnectionKey: "outer",
		Options: json.RawMessage(`{"detour":"inner","version":3,"listen":"::","listen_port":8443}`)}
	runtime := map[string]any{"type": "shadowtls", "tag": "node-1-inbound-8", "version": 3,
		"listen": "::", "listen_port": float64(443), "detour": "node-1-inbound-7"}
	if err := publishSharedWebsiteInbound(&in, runtime, settings); err != nil {
		t.Fatal(err)
	}
	var publication map[string]any
	if err := json.Unmarshal(in.Options, &publication); err != nil {
		t.Fatal(err)
	}
	if publication["detour"] != "inner" || runtime["detour"] != "node-1-inbound-7" || publication["listen_port"] != float64(443) {
		t.Fatal("runtime and subscription lost their separate detour identities")
	}
	publisher := connectionPublisher{inboundIDs: map[string]uint{"inner": 7}}
	layer := &model.Inbound{Id: 8, Type: "shadowtls", OutJson: json.RawMessage(`{"type":"shadowtls","tag":"outer","tls":{}}`)}
	connection, valid, err := publisher.shadowTLSConnection(layer, publication)
	if err != nil || !valid || connection.target != 7 {
		t.Fatal("shared transport lost its subscription target", err)
	}
	target := &model.Inbound{Id: 7, Type: "vless"}
	subscription := NativeSubscription{remote: map[*model.Inbound]uint{layer: connection.target, target: 0}, transports: map[uint][]map[string]any{}}
	tags := map[string]bool{"inner": true, "outer": true}
	subscription.Capture(layer, map[string]any{"type": "shadowtls", "tag": "outer"}, tags, "Node")
	subscription.Capture(target, map[string]any{"type": "vless", "tag": "inner"}, tags, "Node")
	outbounds, names := []map[string]any{}, []string{}
	subscription.AddTransports(&outbounds, &names, func(value string, _ map[string]bool) string { return value })
	if len(outbounds) != 2 || len(names) != 1 || names[0] != "Node" || outbounds[1]["detour"] != "outer" {
		t.Fatal("shared ShadowTLS endpoint disappeared from the native subscription", outbounds, names)
	}
}
