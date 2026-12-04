package nodewebsite

import (
	"encoding/json"
	"strings"
	"testing"
)

func websiteConfig(inbounds ...map[string]any) []byte {
	value := map[string]any{ConfigKey: Settings{Domain: "node.example.com", CertificatePath: "managed:primary", KeyPath: "managed:primary"}, "inbounds": inbounds}
	body, _ := json.Marshal(value)
	return body
}

func fixtureTLS(reality bool) map[string]any {
	tls := map[string]any{"enabled": true, "server_name": "other.example.com"}
	if reality {
		tls["reality"] = map[string]any{"enabled": true, "private_key": "unchanged", "handshake": map[string]any{"server": "node.example.com", "server_port": 443}}
	}
	return tls
}

func allocator() PortAllocator {
	port := uint16(30000)
	return func(string) (uint16, error) { port++; return port, nil }
}

func TestNativeFallbackPreservesPublicListenersAndCredentials(t *testing.T) {
	for _, kind := range []string{"vless", "trojan", "shadowtls", "hysteria2"} {
		t.Run(kind, func(t *testing.T) {
			in := map[string]any{"type": kind, "tag": "vpn", "listen": "::", "listen_port": 443, "users": []any{map[string]any{"name": "client", "password": "unchanged"}}}
			if kind != "shadowtls" {
				in["tls"] = fixtureTLS(kind == "vless")
			} else {
				in["version"], in["password"] = 2, "unchanged"
			}
			body, plan, err := Build(websiteConfig(in), allocator())
			if err != nil {
				t.Fatal(err)
			}
			var value map[string]any
			_ = json.Unmarshal(body, &value)
			actual := value["inbounds"].([]any)[0].(map[string]any)
			if actual["listen"] != "::" || actual["listen_port"] != float64(443) || len(actual["users"].([]any)) != 1 || plan == nil {
				t.Fatal("fallback changed public listener or user access")
			}
			if _, leaked := value[ConfigKey]; leaked {
				t.Fatal("website metadata reached sing-box")
			}
			assertNativeTarget(t, kind, actual, plan)
		})
	}
}

func TestShadowTLSWebsiteRequiresOrdinaryHTTPFallback(t *testing.T) {
	for _, value := range []any{nil, 0, 1, float64(0), float64(1), float64(4), "3"} {
		in := map[string]any{"type": "shadowtls", "version": value, "handshake": map[string]any{"server": "original.example.com", "server_port": 443}}
		if Mode(in) != "" {
			t.Fatalf("ShadowTLS version %v was advertised as a website", value)
		}
		body, _, err := Build(websiteConfig(in), allocator())
		if err != nil {
			t.Fatal(err)
		}
		var config map[string]any
		if err := json.Unmarshal(body, &config); err != nil {
			t.Fatal(err)
		}
		actual := config["inbounds"].([]any)[0].(map[string]any)
		if actual["handshake"].(map[string]any)["server"] != "original.example.com" {
			t.Fatal("an unsupported ShadowTLS version had its native handshake replaced")
		}
	}
	for _, version := range []any{2, 3, float64(2), float64(3)} {
		if Mode(map[string]any{"type": "shadowtls", "version": version}) != "shadowtls" {
			t.Fatalf("ShadowTLS version %v lost native HTTP fallback support", version)
		}
	}
}

func TestShadowTLSV3WebsitePreservesPairAndCredentials(t *testing.T) {
	in := map[string]any{"type": "shadowtls", "tag": "transport", "version": 3, "listen": "::", "listen_port": 443,
		"detour": "paired-inner", "wildcard_sni": "all", "users": []any{map[string]any{"name": "client", "password": "unchanged"}},
		"handshake_for_server_name": map[string]any{"original.example.com": map[string]any{"server": "original.example.com", "server_port": 443}}}
	body, plan, err := Build(websiteConfig(in), allocator())
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(body, &config); err != nil {
		t.Fatal(err)
	}
	actual := config["inbounds"].([]any)[0].(map[string]any)
	if actual["detour"] != "paired-inner" || actual["users"].([]any)[0].(map[string]any)["password"] != "unchanged" || actual["version"] != float64(3) {
		t.Fatal("website fallback changed ShadowTLS authentication or its inner protocol")
	}
	assertNativeTarget(t, "shadowtls", actual, plan)
}

func TestWebTransportUsesPrivateBackendAndReplacesForwardedHeaders(t *testing.T) {
	for _, mode := range []string{"ws", "httpupgrade", "http", "grpc"} {
		t.Run(mode, func(t *testing.T) {
			in := map[string]any{"type": "vless", "tag": "vpn", "listen": "::", "listen_port": 443, "tls": fixtureTLS(false), "transport": map[string]any{"type": mode, "path": "/connect", "service_name": "connect"}}
			body, plan, err := Build(websiteConfig(in), allocator())
			if err != nil {
				t.Fatal(err)
			}
			var value map[string]any
			_ = json.Unmarshal(body, &value)
			backend := value["inbounds"].([]any)[0].(map[string]any)
			if backend["listen"] != "127.0.0.1" || backend["tls"] != nil || len(plan.Sites) != 1 || plan.Sites[0].Port != 443 {
				t.Fatal("web transport was not isolated from the public listener")
			}
			rendered, err := Render(*plan)
			if err != nil || !strings.Contains(rendered, "X-Forwarded-For $remote_addr") || strings.Contains(rendered, "$proxy_add_x_forwarded_for") || !strings.Contains(rendered, "Forwarded \"\"") {
				t.Fatal("untrusted forwarded headers were preserved", err)
			}
		})
	}
}

func TestRealityWebTransportsKeepPublicListeners(t *testing.T) {
	for _, mode := range []string{"ws", "httpupgrade", "http", "grpc"} {
		t.Run(mode, func(t *testing.T) {
			in := map[string]any{"type": "vless", "tag": "vpn", "listen": "::", "listen_port": 443,
				"tls": fixtureTLS(true), "transport": map[string]any{"type": mode}}
			body, plan, err := Build(websiteConfig(in), allocator())
			if err != nil {
				t.Fatal(err)
			}
			var value map[string]any
			if err := json.Unmarshal(body, &value); err != nil {
				t.Fatal(err)
			}
			actual := value["inbounds"].([]any)[0].(map[string]any)
			if len(plan.Sites) != 0 || actual["listen"] != "::" || actual["listen_port"] != float64(443) {
				t.Fatal("REALITY transport lost native public listener")
			}
			assertNativeTarget(t, "vless", actual, plan)
		})
	}
}

func TestUnsupportedProtocolsAndObfuscationDoNotAcquireFakeFallback(t *testing.T) {
	for _, kind := range []string{"tuic", "hysteria", "anytls", "shadowsocks", "snell", "socks", "http", "mixed", "vmess"} {
		if Mode(map[string]any{"type": kind, "tls": fixtureTLS(false)}) != "" {
			t.Fatal("unsupported raw protocol acquired a website", kind)
		}
	}
	if Mode(map[string]any{"type": "hysteria2", "tls": fixtureTLS(false), "obfs": map[string]any{"type": "salamander"}}) != "" {
		t.Fatal("obfuscated UDP was advertised as browser HTTP/3")
	}
}

func TestUnsafeDomainAndTransportPathAreRejected(t *testing.T) {
	settings := Settings{Domain: "node.example.com;include", CertificatePath: "cert", KeyPath: "key"}
	if settings.Validate() == nil {
		t.Fatal("nginx directive injection accepted in domain")
	}
	for _, path := range []string{"connect", "/vpn;return", "/vpn\n}", "/$uri"} {
		_, _, err := Build(websiteConfig(map[string]any{"type": "vmess", "listen": "::", "listen_port": 443, "tls": fixtureTLS(false), "transport": map[string]any{"type": "ws", "path": path}}), allocator())
		if err == nil {
			t.Fatal("unsafe proxy path accepted", path)
		}
	}
}

func TestRootHTTPDoesNotReplaceIndistinguishableBrowserRequests(t *testing.T) {
	for _, method := range []string{"GET", "HEAD"} {
		in := map[string]any{"type": "vless", "tls": fixtureTLS(false), "transport": map[string]any{"type": "http", "path": "/", "method": method}}
		if Mode(in) != "" {
			t.Fatal("an indistinguishable root request acquired a website", method)
		}
		in["transport"].(map[string]any)["path"] = "/connect"
		if Mode(in) != "http" {
			t.Fatal("a separate path lost HTTP website support", method)
		}
	}
}

func TestProxyDoesNotDiscardTLSAuthenticationPolicy(t *testing.T) {
	in := map[string]any{"type": "vless", "transport": map[string]any{"type": "ws"},
		"tls": map[string]any{"enabled": true, "client_certificate": []string{"certificate"}}}
	if Mode(in) != "" {
		t.Fatal("nginx frontend silently removed client-certificate authentication")
	}
	in["tls"] = map[string]any{"enabled": true, "min_version": "1.3"}
	in["tag"], in["listen"], in["listen_port"] = "vpn", "::", 443
	in["transport"].(map[string]any)["path"] = "/connect"
	_, plan, err := Build(websiteConfig(in), allocator())
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := Render(*plan)
	if err != nil || strings.Count(rendered, "ssl_protocols TLSv1.3;") != 1 {
		t.Fatal("nginx frontend weakened a TLS 1.3-only listener", err)
	}
}

func assertNativeTarget(t *testing.T, kind string, actual map[string]any, plan *Plan) {
	t.Helper()
	switch kind {
	case "shadowtls":
		target := actual["handshake"].(map[string]any)
		if target["server"] != "127.0.0.1" || target["server_port"] != float64(plan.HTTPS) || actual["handshake_for_server_name"] != nil || actual["wildcard_sni"] != "off" {
			t.Fatal("ShadowTLS did not keep ordinary TLS on its private website target")
		}
	case "vless":
		tls := actual["tls"].(map[string]any)
		reality := tls["reality"].(map[string]any)
		target := reality["handshake"].(map[string]any)
		if tls["server_name"] != plan.Settings.Domain || target["server"] != "127.0.0.1" || target["server_port"] != float64(plan.HTTPS) || reality["private_key"] != "unchanged" {
			t.Fatal("REALITY did not use the private website TLS target")
		}
	case "hysteria2":
		if actual["masquerade"].(map[string]any)["type"] != "proxy" {
			t.Fatal("HTTP/3 website was not configured")
		}
	}
}
