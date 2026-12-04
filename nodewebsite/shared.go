package nodewebsite

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"strings"

	"github.com/alireza0/s-ui/core/ingressproxy"
)

type PublicListener struct {
	Listen  string
	Port    uint16
	Network string
}

type Group struct {
	Listen string
	Port   uint16
	TLS    bool
	HTTP2  bool
	Proxy  bool
	Sites  []int
}

// SharedMode is narrower than website support: policies or transports that
// cannot share a TLS socket retain their original, independently masked port.
func SharedMode(in map[string]any) string {
	mode := Mode(in)
	if mode == "" {
		// Sharing assigns a distinct path, so a saved root GET/HEAD transport
		// can be separated from browser requests without changing its method.
		tls, _ := in["tls"].(map[string]any)
		transport, _ := in["transport"].(map[string]any)
		kind, _ := in["type"].(string)
		reality, _ := tls["reality"].(map[string]any)
		if tls["enabled"] == true && reality["enabled"] != true && transport["type"] == "http" {
			mode = transportMode(kind, "http", tls)
		}
	}
	if mode == "shadowtls" && in["version"] != 3 && in["version"] != float64(3) {
		return ""
	}
	tls, _ := in["tls"].(map[string]any)
	for _, key := range []string{"min_version", "max_version", "client_authentication", "client_certificate", "client_certificate_path", "client_certificate_public_key_sha256", "cipher_suites", "curve_preferences"} {
		if configuredTLSValue(tls[key]) {
			return ""
		}
	}
	if ech, _ := tls["ech"].(map[string]any); ech["enabled"] == true {
		return ""
	}
	listen, _ := in["listen"].(string)
	if listen != "::" && listen != "0.0.0.0" {
		return ""
	}
	if mode != "shadowtls" && in["detour"] != nil && in["detour"] != "" {
		return ""
	}
	return mode
}

// ProjectShared alters only a compiled/publication copy, never the saved
// authoring options. Stable disjoint paths distinguish protocols on one socket.
func ProjectShared(in map[string]any, port uint16) {
	in["listen"], in["listen_port"] = "::", float64(port)
	transport, _ := in["transport"].(map[string]any)
	mode, _ := transport["type"].(string)
	if mode != "ws" && mode != "httpupgrade" && mode != "http" && mode != "grpc" {
		return
	}
	tag, _ := in["tag"].(string)
	digest := sha256.Sum256([]byte(tag))
	key := "sui-" + hex.EncodeToString(digest[:12])
	if mode == "grpc" {
		transport["service_name"] = key
	} else {
		transport["path"] = "/" + key
	}
}

type sharedChain struct {
	shadow, trojan map[string]any
	realities      []map[string]any
	web            []map[string]any
	tags           map[string]bool
	auth           map[string]bool
	udp            bool
}

func (s Settings) udpPort() uint16 {
	if s.SharedUDPPort != 0 {
		return s.SharedUDPPort
	}
	return s.PublicPort
}

func (p *Plan) configureShared(config map[string]any, inbounds []any, allocate PortAllocator) (map[string]bool, error) {
	if p.Settings.PublicPort == 0 {
		return map[string]bool{}, nil
	}
	chain, err := p.sharedChain(inbounds)
	if err != nil {
		return nil, err
	}
	public := PublicListener{"::", p.Settings.PublicPort, "tcp"}
	p.Public = append(p.Public, public)
	for _, in := range chain.web {
		mode := SharedMode(in)
		if mode == "hysteria2" {
			if err := p.configure(in, mode, allocate); err != nil {
				return nil, err
			}
			p.Public = append(p.Public, PublicListener{"::", p.Settings.udpPort(), "udp"})
			continue
		}
		if err := p.sharedWeb(in, mode, allocate); err != nil {
			return nil, err
		}
	}
	if err := p.sharedNative(config, chain, allocate); err != nil {
		return nil, err
	}
	return chain.tags, nil
}

func (p *Plan) sharedChain(inbounds []any) (sharedChain, error) {
	chain := sharedChain{tags: map[string]bool{}, auth: map[string]bool{}}
	wanted := map[string]bool{}
	for _, tag := range p.Settings.Shared {
		if tag == "" || wanted[tag] {
			return chain, errors.New("node_website_shared_invalid")
		}
		wanted[tag] = true
	}
	var separate []map[string]any
	for _, item := range inbounds {
		in, ok := item.(map[string]any)
		if !ok {
			return chain, errors.New("node_website_inbound_invalid")
		}
		tag, _ := in["tag"].(string)
		if !wanted[tag] {
			separate = append(separate, in)
			continue
		}
		if err := chain.append(in, p.Settings); err != nil {
			return chain, err
		}
	}
	if len(chain.tags) != len(wanted) {
		return chain, errors.New("node_website_shared_invalid")
	}
	var udpPort uint16
	if chain.udp {
		udpPort = p.Settings.udpPort()
	}
	for _, in := range separate {
		if sharedListenerConflict(in, p.Settings.PublicPort, udpPort) {
			return chain, errors.New("node_website_listener_conflict")
		}
	}
	return chain, nil
}

func (c *sharedChain) append(in map[string]any, settings Settings) error {
	mode := SharedMode(in)
	if mode == "" {
		return errors.New("node_website_shared_unsupported")
	}
	port, _ := in["listen_port"].(float64)
	expected := settings.PublicPort
	if mode == "hysteria2" {
		expected = settings.udpPort()
	}
	if port != float64(expected) {
		return errors.New("node_website_shared_invalid")
	}
	tag, _ := in["tag"].(string)
	if c.tags[tag] {
		return errors.New("node_website_shared_invalid")
	}
	c.tags[tag] = true
	switch mode {
	case "reality":
		return c.appendReality(in)
	case "shadowtls":
		if c.shadow != nil {
			return errors.New("node_website_listener_conflict")
		}
		c.shadow = in
	case "trojan":
		if c.trojan != nil {
			return errors.New("node_website_listener_conflict")
		}
		c.trojan = in
	case "hysteria2":
		if c.udp {
			return errors.New("node_website_listener_conflict")
		}
		c.udp = true
		c.web = append(c.web, in)
	default:
		c.web = append(c.web, in)
	}
	return nil
}

func (p *Plan) sharedWeb(in map[string]any, mode string, allocate PortAllocator) error {
	tag, _ := in["tag"].(string)
	backend, err := allocate("website-proxy/" + tag)
	if err != nil {
		return err
	}
	path, method, err := transportRoute(mode, in["transport"].(map[string]any))
	if err != nil {
		return err
	}
	for _, site := range p.Sites {
		if site.Shared && (strings.HasPrefix(path, site.Path) || strings.HasPrefix(site.Path, path)) {
			return errors.New("node_website_route_conflict")
		}
	}
	p.Sites = append(p.Sites, Site{Tag: tag, Listen: "::", Port: p.Settings.PublicPort, Backend: backend, Path: path, Mode: mode, Method: method, TLS12: true, TLS13: true, Shared: true})
	in["listen"], in["listen_port"] = "127.0.0.1", backend
	delete(in, "tls")
	delete(in, "tcp_fast_open")
	return nil
}

func (p *Plan) groupSites() []int {
	var indexes []int
	for index, site := range p.Sites {
		if site.Shared {
			indexes = append(indexes, index)
		}
	}
	return indexes
}

func loopback(port uint16) netip.AddrPort {
	return netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), port)
}

func (p *Plan) addProxyOutbound(config map[string]any, tag string, port uint16) {
	items, _ := config["outbounds"].([]any)
	items = append(items, map[string]any{"type": ingressproxy.OutboundType, "tag": tag, "target": loopback(port).String()})
	config["outbounds"] = items
}

func (c *sharedChain) appendReality(in map[string]any) error {
	identities, err := RealityAuthKeys(in)
	if err != nil {
		return err
	}
	for _, identity := range identities {
		if c.auth[identity] {
			return errors.New("node_website_listener_conflict")
		}
	}
	for _, identity := range identities {
		c.auth[identity] = true
	}
	c.realities = append(c.realities, in)
	return nil
}
