package nodewebsite

import (
	"encoding/json"
	"strings"
	"testing"
)

func sharedConfig(t *testing.T, inbounds ...map[string]any) []byte {
	t.Helper()
	settings := Settings{Domain: "node.example.com", CertificatePath: "managed:primary", KeyPath: "managed:primary", PublicPort: 443}
	for _, in := range inbounds {
		tag := in["tag"].(string)
		settings.Shared = append(settings.Shared, tag)
		ProjectShared(in, 443)
	}
	body, err := json.Marshal(map[string]any{ConfigKey: settings, "inbounds": inbounds, "outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}}})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func sharedInbound(tag, kind, mode string) map[string]any {
	in := map[string]any{"type": kind, "tag": tag, "listen": "::", "listen_port": 8443, "tls": fixtureTLS(false)}
	if mode == "reality" {
		in["tls"] = fixtureTLS(true)
		in["tls"].(map[string]any)["reality"].(map[string]any)["private_key"] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	} else if mode != "" {
		in["transport"] = map[string]any{"type": mode, "path": "/", "service_name": ""}
	}
	return in
}

func TestSharedNativeStagesIncludeRealityTransportsAndShadowTLS(t *testing.T) {
	entries := []map[string]any{{"type": "shadowtls", "tag": "shadow", "listen": "::", "version": float64(3), "detour": "paired-inner"}, sharedInbound("trojan", "trojan", "")}
	for index, mode := range []string{"", "ws", "httpupgrade", "http", "grpc"} {
		in := sharedInbound("reality-"+mode, "vless", "reality")
		in["tls"].(map[string]any)["reality"].(map[string]any)["short_id"] = []any{[]string{"01", "02", "03", "04", "05"}[index]}
		if mode != "" {
			in["transport"] = map[string]any{"type": mode, "path": "/proxy", "service_name": "proxy"}
		}
		entries = append(entries, in)
	}
	body, plan, err := Build(sharedConfig(t, entries...), allocator())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Origins) != 7 || len(plan.Groups) != 2 {
		t.Fatal("compatible native authentication stages were dropped", plan)
	}
	var config map[string]any
	if err := json.Unmarshal(body, &config); err != nil {
		t.Fatal(err)
	}
	inbounds := config["inbounds"].([]any)
	for index, item := range inbounds {
		in := item.(map[string]any)
		if index == 0 {
			if in["listen"] != "::" || in["listen_port"] != float64(443) || in["detour"] != "paired-inner" {
				t.Fatal("ShadowTLS lost the public socket or its authenticated inner protocol")
			}
		} else if in["listen"] != "127.0.0.1" || in["listen_port"] == float64(443) {
			t.Fatal("a downstream native stage escaped its protected private listener", in["tag"])
		}
	}
}

func TestSharedPlanCoalescesTwelveWebTransportsWithNativeAnchors(t *testing.T) {
	entries := []map[string]any{sharedInbound("reality", "vless", "reality"), sharedInbound("trojan", "trojan", ""), sharedInbound("hy2", "hysteria2", "")}
	for _, kind := range []string{"vless", "vmess", "trojan"} {
		for _, mode := range []string{"ws", "httpupgrade", "http", "grpc"} {
			entries = append(entries, sharedInbound(kind+"-"+mode, kind, mode))
		}
	}
	body, plan, err := Build(sharedConfig(t, entries...), allocator())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Sites) != 12 || len(plan.Groups) != 2 || len(plan.Origins) != 2 || len(plan.Public) != 2 {
		t.Fatal("shared socket plan has the wrong ownership", plan)
	}
	var config map[string]any
	if err := json.Unmarshal(body, &config); err != nil {
		t.Fatal(err)
	}
	actual := config["inbounds"].([]any)
	reality := actual[0].(map[string]any)
	trojan := actual[1].(map[string]any)
	if reality["listen_port"] != float64(443) || trojan["listen"] != "127.0.0.1" || trojan["listen_port"] == float64(443) {
		t.Fatal("native authentication anchors did not form one public chain")
	}
	handshake := reality["tls"].(map[string]any)["reality"].(map[string]any)["handshake"].(map[string]any)
	if handshake["server_port"] != trojan["listen_port"] || handshake["detour"] == nil {
		t.Fatal("REALITY did not use the protected source-preserving hop")
	}
	if len(config["route"].(map[string]any)["rules"].([]any)) != 2 {
		t.Fatal("native Trojan fallbacks lost the exact private destination routes")
	}
	rendered, err := Render(*plan)
	if err != nil || strings.Count(rendered, "proxy_protocol;") != 2 || !strings.Contains(rendered, "X-Forwarded-For $proxy_protocol_addr") {
		t.Fatal("nginx did not preserve the physical client source", err)
	}
	if strings.Count(rendered, "grpc_pass ") != 12 || strings.Count(rendered, "proxy_pass ") != 12 {
		t.Fatal("one of the shared transport routes disappeared")
	}
}

func TestSharedHTTPSWebsiteExistsWithoutTCPProtocols(t *testing.T) {
	_, plan, err := Build(sharedConfig(t), allocator())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Groups) != 1 || plan.Groups[0].Port != 443 || plan.Groups[0].Listen != "::" || !plan.Groups[0].TLS {
		t.Fatal("UDP-only or empty nodes lost their public HTTPS website")
	}
}

func TestSharedRootGETTransportGetsDistinctWebsiteRoute(t *testing.T) {
	in := sharedInbound("root-get", "vless", "http")
	in["transport"].(map[string]any)["method"] = "GET"
	if Mode(in) != "" || SharedMode(in) != "http" {
		t.Fatal("root GET transport was not separated from ordinary browser mode")
	}
	_, plan, err := Build(sharedConfig(t, in), allocator())
	if err != nil || len(plan.Sites) != 1 || plan.Sites[0].Path == "/" || plan.Sites[0].Method != "GET" {
		t.Fatal("shared GET transport lost its method or retained the ambiguous root path", err)
	}
}

func TestSharedPlanRejectsUnsupportedAndDuplicateAnchors(t *testing.T) {
	for _, kind := range []string{"tuic", "shadowtls", "anytls", "shadowsocks", "hysteria", "socks", "http", "mixed", "naive", "snell", "vmess"} {
		if _, _, err := Build(sharedConfig(t, sharedInbound("unsupported", kind, "")), allocator()); err == nil {
			t.Fatal("an unsupported raw protocol acquired a shared web socket", kind)
		}
	}
	for _, kind := range []string{"reality", "trojan", "hysteria2"} {
		protocol, mode := kind, ""
		if kind == "reality" {
			protocol, mode = "vless", "reality"
		}
		if _, _, err := Build(sharedConfig(t, sharedInbound("a", protocol, mode), sharedInbound("b", protocol, mode)), allocator()); err == nil {
			t.Fatal("multiple indistinguishable native anchors acquired one socket", kind)
		}
	}
}

func TestSharedProjectionIsStableAndDoesNotMutateDisabledConfig(t *testing.T) {
	a, b := sharedInbound("a", "vless", "ws"), sharedInbound("b", "vmess", "ws")
	ProjectShared(a, 443)
	ProjectShared(b, 443)
	first := a["transport"].(map[string]any)["path"]
	if first == b["transport"].(map[string]any)["path"] {
		t.Fatal("shared root routes are ambiguous")
	}
	ProjectShared(a, 443)
	if a["transport"].(map[string]any)["path"] != first {
		t.Fatal("repeated application changed a subscription path")
	}
	original, _ := json.Marshal(map[string]any{"inbounds": []any{sharedInbound("ordinary", "vless", "ws")}})
	actual, plan, err := Build(original, allocator())
	if err != nil || plan != nil || string(actual) != string(original) {
		t.Fatal("disabled website changed the ordinary configuration", err)
	}
}

func TestSharedPoliciesAreNeverSilentlyWeakened(t *testing.T) {
	for _, field := range []string{"min_version", "max_version", "cipher_suites", "curve_preferences", "client_certificate", "client_authentication"} {
		in := sharedInbound("restricted", "vless", "ws")
		in["tls"].(map[string]any)[field] = "configured"
		if SharedMode(in) != "" {
			t.Fatal("a restricted TLS policy was merged into an unrelated TLS socket", field)
		}
	}
	for _, kind := range []string{"salamander", "gecko"} {
		in := sharedInbound("obfuscated", "hysteria2", "")
		in["obfs"] = map[string]any{"type": kind}
		if SharedMode(in) != "" {
			t.Fatal("obfuscated UDP was presented as an ordinary HTTP/3 website", kind)
		}
	}
}
