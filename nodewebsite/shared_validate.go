package nodewebsite

import (
	"errors"
	"strings"

	"github.com/alireza0/s-ui/core/ingressproxy"
)

// The public TCP listener binds both IP families. UDP is reserved only when a
// native HTTP/3 inbound is part of the shared group.
func sharedListenerConflict(in map[string]any, port, udpPort uint16) bool {
	actual, _ := in["listen_port"].(float64)
	tcp, udp := actual == float64(port), udpPort != 0 && actual == float64(udpPort)
	kind, _ := in["type"].(string)
	transport, _ := in["transport"].(map[string]any)
	if kind == "tuic" || kind == "hysteria2" || kind == "hysteria" || transport["type"] == "quic" {
		return udp
	}
	if kind == "shadowsocks" || kind == "naive" {
		if in["network"] == "udp" {
			return udp
		}
		if in["network"] != "tcp" {
			return tcp || udp
		}
	}
	return tcp
}

// ValidateAuthoring keeps runtime-only forwarding identities out of templates
// and the desired JSON editor. They are generated from the trusted plan only.
func ValidateAuthoring(config map[string]any) error {
	items, _ := config["outbounds"].([]any)
	for _, item := range items {
		out, _ := item.(map[string]any)
		tag, _ := out["tag"].(string)
		if out["type"] == ingressproxy.OutboundType || strings.HasPrefix(tag, "website-handshake/") || strings.HasPrefix(tag, "website-fallback/") {
			return errors.New("node_website_managed_configuration")
		}
	}
	return nil
}
