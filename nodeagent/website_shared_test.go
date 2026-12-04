//go:build with_utls && with_quic

package nodeagent

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	ipruntime "github.com/alireza0/s-ui/antiabuse/runtime"
	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/nodecert"
	"github.com/alireza0/s-ui/nodewebsite"
	M "github.com/sagernet/sing/common/metadata"
)

func TestSharedWebsiteNativeAuthenticationAndWebTransports(t *testing.T) {
	requireWebsiteBinary(t)
	for _, anchors := range []struct{ reality, trojan bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		name := "nginx"
		if anchors.reality {
			name += "/reality"
		}
		if anchors.trojan {
			name += "/trojan"
		}
		t.Run(name, func(t *testing.T) { testSharedWebsite(t, anchors.reality, anchors.trojan) })
	}
}

func testSharedWebsite(t *testing.T, reality, trojan bool) {
	t.Helper()
	port, state := freeV2Port(t), t.TempDir()
	factory, roots := resourceCertificateFactory(t)
	bundle := factory("node.example.com", 1, time.Now().Add(time.Hour))
	meta, err := nodecert.Install(state, bundle, "node.example.com", roots)
	requireNodeTestSuccess(t, err)
	settings := nodewebsite.Settings{Domain: "node.example.com", CertificatePath: meta.CertificatePath, KeyPath: meta.KeyPath, PublicPort: uint16(port)}
	var servers, clients []any
	add := func(tag, kind, mode string) {
		server, client := sharedWebsiteEndpoint(t, settings, bundle.Certificate, tag, kind, mode)
		servers, clients = append(servers, server), append(clients, client)
		settings.Shared = append(settings.Shared, tag)
	}
	if reality {
		add("native-reality", "vless", "reality")
		for _, mode := range []string{"ws", "httpupgrade", "http", "grpc"} {
			add("reality-"+mode, "vless", "reality/"+mode)
		}
	}
	if trojan {
		add("native-trojan", "trojan", "")
	}
	for _, kind := range []string{"vless", "vmess", "trojan"} {
		for _, mode := range []string{"ws", "httpupgrade", "http", "grpc"} {
			add(kind+"-"+mode, kind, mode)
		}
	}
	if reality && trojan {
		// The authenticated ShadowTLS stream is injected into the same VLESS
		// entry whose native REALITY/WS listener is private in this plan.
		servers = append(servers, map[string]any{"type": "shadowtls", "tag": "native-shadow", "listen": "::", "listen_port": port,
			"version": 3, "detour": "reality-ws", "handshake": map[string]any{"server": settings.Domain, "server_port": 443},
			"users": []any{map[string]any{"name": "user", "password": "test-only"}}})
		clients = append(clients,
			map[string]any{"type": "shadowtls", "tag": "shadow-transport", "server": "127.0.0.1", "server_port": port, "inet4_bind_address": "127.0.0.2",
				"version": 3, "password": "test-only", "tls": map[string]any{"enabled": true, "server_name": settings.Domain, "certificate": bundle.Certificate, "min_version": "1.3"}},
			map[string]any{"type": "vless", "tag": "native-shadow", "server": "127.0.0.1", "server_port": port,
				"uuid": "11111111-1111-4111-8111-111111111111", "detour": "shadow-transport"})
		settings.Shared = append(settings.Shared, "native-shadow")
	}
	runtime := NewCoreRuntimeWithState(state)
	t.Cleanup(func() { assertSharedWebsiteClose(t, runtime.Close) })
	config, err := json.Marshal(map[string]any{nodewebsite.ConfigKey: settings, "inbounds": servers, "outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}}})
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, runtime.ApplySafe(config))
	users := map[ipruntime.Identity]string{}
	for _, tag := range settings.Shared {
		users[ipruntime.Identity{Inbound: tag, User: "user"}] = "same-client"
	}
	runtime.ipRuntime.SetUsers(users)
	runtime.ipRuntime.SetEnabled(true)
	assertWebsitePage(t, port, &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: settings.Domain})
	proxy := core.NewCore()
	t.Cleanup(func() { assertSharedWebsiteClose(t, proxy.Stop) })
	body, err := json.Marshal(map[string]any{"outbounds": clients})
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, proxy.Start(body))
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "authenticated") }))
	t.Cleanup(backend.Close)
	for _, tag := range settings.Shared {
		assertSharedWebsiteProxy(t, proxy, tag, backend.URL)
	}
	entries := runtime.ipRuntime.Report("local").Snapshot.Entries
	if len(entries) != 1 || entries[0].Address != netip.MustParseAddr("127.0.0.2") {
		t.Fatalf("shared authentication chain lost the physical source: %+v", entries)
	}
	request := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: settings.Domain}}, Timeout: 5 * time.Second}
	response, err := request.Get("https://127.0.0.1:" + strconv.Itoa(port) + "/unknown-path")
	requireNodeTestSuccess(t, err)
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatal("ordinary port probes did not reach the website")
	}
}

func assertSharedWebsiteClose(t *testing.T, closeRuntime func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- closeRuntime() }()
	select {
	case err := <-done:
		if err != nil {
			t.Error("shared listener shutdown failed", err)
		}
	case <-time.After(8 * time.Second):
		t.Error("shared listener shutdown exceeded its bounded stop interval")
	}
}

func sharedWebsiteEndpoint(t *testing.T, settings nodewebsite.Settings, certificate, tag, kind, mode string) (map[string]any, map[string]any) {
	t.Helper()
	port := int(settings.PublicPort)
	realityMode := mode == "reality" || strings.HasPrefix(mode, "reality/")
	transportMode := mode
	if realityMode {
		transportMode = strings.TrimPrefix(strings.TrimPrefix(mode, "reality"), "/")
	}
	var transport map[string]any
	if transportMode != "" {
		transport = websiteTestTransport(transportMode, []string{""})
	}
	server, client := websiteProxyOptions(kind, port, transport)
	if transport == nil {
		delete(server, "transport")
		delete(client, "transport")
	}
	server["tag"], client["tag"], server["listen"] = tag, tag, "::"
	server["tls"] = map[string]any{"enabled": true, "server_name": settings.Domain, "certificate_path": settings.CertificatePath, "key_path": settings.KeyPath}
	client["tls"] = map[string]any{"enabled": true, "server_name": settings.Domain, "certificate": certificate}
	if realityMode {
		configureWebsiteReality(t, server["tls"].(map[string]any), client["tls"].(map[string]any), transportMode)
	}
	nodewebsite.ProjectShared(server, uint16(port))
	if transportMode != "" {
		client["transport"] = server["transport"]
	}
	return server, client
}

func assertSharedWebsiteProxy(t *testing.T, proxy *core.Core, tag, url string) {
	t.Helper()
	outbound, exists := proxy.GetInstance().Outbound().Outbound(tag)
	if !exists {
		t.Fatal("missing shared connection", tag)
	}
	fetch := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return outbound.DialContext(ctx, network, M.ParseSocksaddr(address))
	}}
	response, err := (&http.Client{Transport: fetch, Timeout: 5 * time.Second}).Get(url)
	if err != nil {
		t.Fatal(tag, err)
	}
	content, err := io.ReadAll(response.Body)
	response.Body.Close()
	fetch.CloseIdleConnections()
	if err != nil || string(content) != "authenticated" {
		t.Fatal("shared port routed to the wrong authentication handler", tag, err)
	}
}
