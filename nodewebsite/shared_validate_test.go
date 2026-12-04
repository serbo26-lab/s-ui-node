package nodewebsite

import (
	"encoding/json"
	"testing"
)

func TestSharedSocketsRespectTCPAndUDPOwnership(t *testing.T) {
	for _, kind := range []string{"tuic", "hysteria", "hysteria2", "shadowsocks", "naive", "vmess"} {
		for _, udp := range []bool{false, true} {
			t.Run(kind+map[bool]string{false: "/tcp", true: "/tcp-and-udp"}[udp], func(t *testing.T) {
				testSharedSocketOwnership(t, kind, udp)
			})
		}
	}
	udpOnly := map[string]any{"type": "shadowsocks", "listen_port": float64(443), "network": "udp"}
	if sharedListenerConflict(udpOnly, 443, 0) || !sharedListenerConflict(udpOnly, 443, 443) {
		t.Fatal("explicit UDP-only listener was treated as TCP")
	}
}

func testSharedSocketOwnership(t *testing.T, kind string, udp bool) {
	t.Helper()

	in := sharedInbound("separate", kind, "")
	in["listen_port"] = float64(443)
	expected := udp || kind == "shadowsocks" || kind == "naive" || kind == "vmess"
	udpPort := uint16(0)
	if udp {
		udpPort = 443
	}
	if sharedListenerConflict(in, 443, udpPort) != expected {
		t.Fatal("an unrelated socket was stolen or an overlapping listener accepted")
	}
	in["listen_port"] = float64(65536 + 443)
	if sharedListenerConflict(in, 443, udpPort) {
		t.Fatal("invalid port wrapped to a public port")
	}
}

func TestSharedPlanKeepsIndependentTCPAndUDPPorts(t *testing.T) {
	var config map[string]any
	if err := json.Unmarshal(sharedConfig(t, sharedInbound("hy2", "hysteria2", "")), &config); err != nil {
		t.Fatal(err)
	}
	config[ConfigKey].(map[string]any)["shared_udp_port"] = float64(8443)
	config["inbounds"].([]any)[0].(map[string]any)["listen_port"] = float64(8443)
	body, _ := json.Marshal(config)
	_, plan, err := Build(body, allocator())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Public) != 2 || plan.Public[0].Network != "tcp" || plan.Public[0].Port != 443 || plan.Public[1].Network != "udp" || plan.Public[1].Port != 8443 {
		t.Fatal("busy UDP moved the independent TCP website socket", plan.Public)
	}
}

func TestSharedPlanRejectsConflictingUnselectedUDP(t *testing.T) {
	body := sharedConfig(t, sharedInbound("hy2", "hysteria2", ""))
	var config map[string]any
	if err := json.Unmarshal(body, &config); err != nil {
		t.Fatal(err)
	}
	in := sharedInbound("tuic", "tuic", "")
	in["listen_port"] = float64(443)
	config["inbounds"] = append(config["inbounds"].([]any), in)
	body, _ = json.Marshal(config)
	if _, _, err := Build(body, allocator()); err == nil {
		t.Fatal("TUIC and native HTTP/3 acquired the same UDP socket")
	}
}

func TestWebsiteRejectsAuthoredInternalForwardingIdentities(t *testing.T) {
	for _, outbound := range []map[string]any{
		{"type": "internal_node_proxy", "tag": "manual"},
		{"type": "direct", "tag": "website-handshake/manual"},
		{"type": "direct", "tag": "website-fallback/manual/443"},
	} {
		var config map[string]any
		if err := json.Unmarshal(sharedConfig(t), &config); err != nil {
			t.Fatal(err)
		}
		config["outbounds"] = []any{outbound}
		body, _ := json.Marshal(config)
		if _, _, err := Build(body, allocator()); ErrorCode(err) != "node_website_managed_configuration" {
			t.Fatal("authoring config acquired runtime forwarding rights", err)
		}
	}
}
