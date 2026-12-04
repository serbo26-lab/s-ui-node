// Package nodewebsite owns the optional node website and compatible proxy fallback.
package nodewebsite

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/core/ingressproxy"
)

const ConfigKey = "node_website"

type Settings struct {
	Domain          string   `json:"domain"`
	CertificatePath string   `json:"certificate_path"`
	KeyPath         string   `json:"key_path"`
	Shared          []string `json:"shared,omitempty"`
	PublicPort      uint16   `json:"public_port,omitempty"`
	SharedUDPPort   uint16   `json:"shared_udp_port,omitempty"`
}

type Site struct {
	Tag     string
	Listen  string
	Port    uint16
	Backend uint16
	Path    string
	Mode    string
	Method  string
	TLS12   bool
	TLS13   bool
	Shared  bool
}

type Plan struct {
	Settings Settings
	HTTP     uint16
	HTTPS    uint16
	Sites    []Site
	Groups   []Group
	Origins  []ingressproxy.Origin
	Public   []PublicListener
}

type PortAllocator func(string) (uint16, error)

// Mode only includes combinations which can also serve an ordinary web request.
func Mode(in map[string]any) string {
	kind, _ := in["type"].(string)
	tls, _ := in["tls"].(map[string]any)
	reality, _ := tls["reality"].(map[string]any)
	transport, _ := in["transport"].(map[string]any)
	transportType, _ := transport["type"].(string)
	if kind == "shadowtls" && transportType == "" {
		switch in["version"] {
		case 2, 3, float64(2), float64(3):
			return "shadowtls"
		default:
			return ""
		}
	}
	if tls["enabled"] != true {
		return ""
	}
	if reality["enabled"] == true {
		if kind == "vless" && transportType != "quic" {
			return "reality"
		}
		return ""
	}
	if kind == "hysteria2" {
		if obfs, _ := in["obfs"].(map[string]any); obfs["type"] != nil && obfs["type"] != "" {
			return ""
		}
		return "hysteria2"
	}
	if transportType == "http" && !rootHTTPDistinguishable(transport) {
		return ""
	}
	return transportMode(kind, transportType, tls)
}

func rootHTTPDistinguishable(transport map[string]any) bool {
	path, _ := transport["path"].(string)
	method, _ := transport["method"].(string)
	return path != "" && path != "/" || method != "GET" && method != "HEAD"
}

func transportMode(kind, transportType string, tls map[string]any) string {
	if kind != "vless" && kind != "vmess" && kind != "trojan" {
		return ""
	}
	switch transportType {
	case "ws", "httpupgrade", "http", "grpc":
		if !proxyTLSSupported(tls) {
			return ""
		}
		return transportType
	case "":
		if kind == "trojan" {
			return "trojan"
		}
	}
	return ""
}

func proxyTLSSupported(tls map[string]any) bool {
	ech, _ := tls["ech"].(map[string]any)
	if ech["enabled"] == true {
		return false
	}
	for _, key := range []string{"client_certificate", "client_certificate_path", "client_certificate_public_key_sha256", "client_authentication", "cipher_suites", "curve_preferences"} {
		if configuredTLSValue(tls[key]) {
			return false
		}
	}
	for _, key := range []string{"min_version", "max_version"} {
		if tls[key] == nil {
			continue
		}
		value, ok := tls[key].(string)
		if !ok || value != "" && value != "1.2" && value != "1.3" {
			return false
		}
	}
	return true
}

func configuredTLSValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case []any:
		return len(v) != 0
	case []string:
		return len(v) != 0
	default:
		return true
	}
}

func (s Settings) Validate() error {
	if s.Domain == "" || len(s.Domain) > 253 || strings.ToLower(s.Domain) != s.Domain || net.ParseIP(s.Domain) != nil {
		return errors.New("node_website_domain_invalid")
	}
	for _, label := range strings.Split(s.Domain, ".") {
		if !validDomainLabel(label) {
			return errors.New("node_website_domain_invalid")
		}
	}
	if s.CertificatePath == "" || s.KeyPath == "" {
		return errors.New("node_website_certificate_required")
	}
	return nil
}

func validDomainLabel(label string) bool {
	if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for _, c := range label {
		if c != '-' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// Build transforms the compiled website projection. Saved authoring ports and
// paths remain outside this runtime copy, ready for ordinary mode restoration.
func Build(config []byte, allocate PortAllocator) ([]byte, *Plan, error) {
	var value map[string]any
	if err := json.Unmarshal(config, &value); err != nil {
		return nil, nil, err
	}
	raw, exists := value[ConfigKey]
	if !exists {
		return config, nil, nil
	}
	body, _ := json.Marshal(raw)
	var settings Settings
	if err := json.Unmarshal(body, &settings); err != nil {
		return nil, nil, err
	}
	if err := settings.Validate(); err != nil {
		return nil, nil, err
	}
	if err := ValidateAuthoring(value); err != nil {
		return nil, nil, err
	}
	plan := &Plan{Settings: settings}
	var err error
	if plan.HTTP, err = allocate("website-http"); err != nil {
		return nil, nil, err
	}
	if plan.HTTPS, err = allocate("website-https"); err != nil {
		return nil, nil, err
	}
	inbounds, _ := value["inbounds"].([]any)
	shared, err := plan.configureShared(value, inbounds, allocate)
	if err != nil {
		return nil, nil, err
	}
	for _, item := range inbounds {
		in, ok := item.(map[string]any)
		if !ok {
			return nil, nil, errors.New("node_website_inbound_invalid")
		}
		if tag, _ := in["tag"].(string); shared[tag] {
			continue
		}
		mode := Mode(in)
		if mode == "" {
			continue
		}
		if err := plan.configure(in, mode, allocate); err != nil {
			return nil, nil, err
		}
	}
	plan.recordDetourOrigins(inbounds)
	delete(value, ConfigKey)
	result, err := json.Marshal(value)
	return result, plan, err
}

func target(port uint16) map[string]any {
	return map[string]any{"server": "127.0.0.1", "server_port": port}
}

func (p *Plan) configure(in map[string]any, mode string, allocate PortAllocator) error {
	tls, _ := in["tls"].(map[string]any)
	if tls != nil {
		tls["server_name"] = p.Settings.Domain
	}
	switch mode {
	case "reality":
		reality := tls["reality"].(map[string]any)
		reality["handshake"] = target(p.HTTPS)
	case "shadowtls":
		in["handshake"] = target(p.HTTPS)
		delete(in, "handshake_for_server_name")
		in["wildcard_sni"] = "off"
	case "trojan":
		in["fallback"] = target(p.HTTP)
		delete(in, "fallback_for_alpn")
		tls["alpn"] = []string{"http/1.1"}
	case "hysteria2":
		in["masquerade"] = map[string]any{"type": "proxy", "url": "http://127.0.0.1:" + strconv.Itoa(int(p.HTTP)), "rewrite_host": false}
	default:
		return p.proxyTransport(in, mode, allocate)
	}
	return nil
}

func (p *Plan) proxyTransport(in map[string]any, mode string, allocate PortAllocator) error {
	port, ok := in["listen_port"].(float64)
	listen, _ := in["listen"].(string)
	if !ok || port < 1 || port > 65535 || port != float64(uint16(port)) || net.ParseIP(listen) == nil {
		return errors.New("node_website_listener_invalid")
	}
	tag, _ := in["tag"].(string)
	backend, err := allocate("website-proxy/" + tag)
	if err != nil {
		return err
	}
	transport := in["transport"].(map[string]any)
	tls := in["tls"].(map[string]any)
	path, method, err := transportRoute(mode, transport)
	if err != nil {
		return err
	}
	for _, site := range p.Sites {
		if site.Port == uint16(port) {
			return fmt.Errorf("node_website_listener_conflict: %d", uint16(port))
		}
	}
	p.Sites = append(p.Sites, Site{Tag: tag, Listen: listen, Port: uint16(port), Backend: backend, Path: path, Mode: mode, Method: method,
		TLS12: tls["min_version"] != "1.3", TLS13: tls["max_version"] != "1.2"})
	in["listen"], in["listen_port"] = "127.0.0.1", backend
	delete(in, "tls")
	delete(in, "tcp_fast_open")
	return nil
}

func transportRoute(mode string, transport map[string]any) (string, string, error) {
	path, _ := transport["path"].(string)
	service, _ := transport["service_name"].(string)
	method := "POST"
	if mode == "http" {
		method, _ = transport["method"].(string)
		if method == "" {
			method = "PUT"
		}
	}
	if mode == "grpc" {
		path = "/" + strings.Trim(service, "/") + "/"
		if service == "" {
			path = "/"
		}
	}
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "\r\n\x00{};$\\\"'?# ") {
		return "", "", errors.New("node_website_transport_path_invalid")
	}
	if !validHTTPMethod(method) {
		return "", "", errors.New("node_website_transport_path_invalid")
	}
	return path, method, nil
}

func validHTTPMethod(method string) bool {
	if method == "" {
		return false
	}
	for _, char := range method {
		if char < 'A' || char > 'Z' {
			return false
		}
	}
	return true
}
