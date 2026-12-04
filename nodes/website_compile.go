package nodes

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodewebsite"
	"gorm.io/gorm"
)

func compileWebsiteSettings(tx *gorm.DB, node model.Node) (nodewebsite.Settings, error) {
	if node.AgentWebsiteVersion < 2 {
		return nodewebsite.Settings{}, errors.New("node_website_agent_update_required")
	}
	ctx := ResolveContext{Parameters: map[string]json.RawMessage{}}
	if err := resourceTLSContext(tx, node, &ctx); err != nil {
		return nodewebsite.Settings{}, err
	}
	var tls struct {
		Domain string `json:"server_name"`
		Cert   string `json:"certificate_path"`
		Key    string `json:"key_path"`
	}
	if len(ctx.Certificates["primary"]) == 0 {
		return nodewebsite.Settings{}, errNodeCertificatePending
	}
	if err := json.Unmarshal(ctx.Certificates["primary"], &tls); err != nil {
		return nodewebsite.Settings{}, err
	}
	settings := nodewebsite.Settings{Domain: strings.ToLower(tls.Domain), CertificatePath: tls.Cert, KeyPath: tls.Key}
	return settings, settings.Validate()
}

// Store the public endpoint projection before the agent moves a web transport
// to loopback. Private nginx ports must never appear in subscriptions.
func publishWebsiteInbound(in *model.NodeInbound, options map[string]any, settings nodewebsite.Settings) error {
	mode := nodewebsite.Mode(options)
	if mode == "" {
		return nil
	}
	domain := settings.Domain
	tls, _ := options["tls"].(map[string]any)
	if tls != nil {
		tls["server_name"] = domain
		if mode != "reality" {
			for _, key := range []string{"certificate", "key", "certificate_provider"} {
				delete(tls, key)
			}
			tls["certificate_path"], tls["key_path"] = settings.CertificatePath, settings.KeyPath
		}
	}
	transport, _ := options["transport"].(map[string]any)
	if transport["type"] == "http" {
		transport["host"] = []string{domain}
	} else if transport["type"] == "httpupgrade" {
		transport["host"] = domain
	}
	var client map[string]any
	if len(in.ClientTLS) > 0 && string(in.ClientTLS) != "null" {
		if err := json.Unmarshal(in.ClientTLS, &client); err != nil {
			return err
		}
	}
	if client == nil {
		client = map[string]any{}
	}
	client["server_name"] = domain
	delete(client, "insecure")
	delete(client, "disable_sni")
	if mode == "trojan" {
		tls["alpn"] = []string{"http/1.1"}
		client["alpn"] = []string{"http/1.1"}
	}
	if mode == "shadowtls" {
		options["handshake"] = map[string]any{"server": domain, "server_port": 443}
		delete(options, "handshake_for_server_name")
	}
	var err error
	in.ClientOptions, err = websitePublicationOptions(in.ClientOptions)
	if err != nil {
		return err
	}
	in.ClientTLS, err = json.Marshal(client)
	if err != nil {
		return err
	}
	in.Options, err = json.Marshal(options)
	return err
}

func websitePublicationOptions(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return raw, nil
	}
	var publication map[string]json.RawMessage
	if err := json.Unmarshal(raw, &publication); err != nil {
		return nil, err
	}
	delete(publication, "addresses")
	return json.Marshal(publication)
}
