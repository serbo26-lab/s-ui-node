//go:build with_quic

package nodeagent

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strconv"
	"testing"
	"time"

	ipruntime "github.com/alireza0/s-ui/antiabuse/runtime"
	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/nodecert"
	"github.com/alireza0/s-ui/nodewebsite"
	M "github.com/sagernet/sing/common/metadata"
)

func TestWebsiteTransportsPreserveVerifiedSource(t *testing.T) {
	requireWebsiteBinary(t)
	for _, kind := range []string{"vless", "vmess", "trojan"} {
		for _, mode := range []string{"ws", "httpupgrade", "http", "grpc"} {
			t.Run(kind+"/"+mode, func(t *testing.T) { testWebsiteTransport(t, kind, mode, false) })
		}
	}
}

func TestWebsiteRealityTransportsKeepNativeFallback(t *testing.T) {
	requireWebsiteBinary(t)
	for _, mode := range []string{"ws", "httpupgrade", "http", "grpc"} {
		t.Run(mode, func(t *testing.T) { testWebsiteTransport(t, "vless", mode, true) })
	}
}

func TestWebsiteDefaultTransportPathsPreserveBrowserAndProxy(t *testing.T) {
	requireWebsiteBinary(t)
	for _, kind := range []string{"vless", "vmess", "trojan"} {
		for _, mode := range []string{"ws", "httpupgrade", "http", "grpc"} {
			paths := []string{""}
			if mode != "grpc" {
				paths = append(paths, "/")
			}
			for _, path := range paths {
				t.Run(kind+"/"+mode+"/"+path, func(t *testing.T) { testWebsiteTransport(t, kind, mode, false, path) })
			}
		}
	}
}

func requireWebsiteBinary(t *testing.T) {
	t.Helper()
	for _, name := range []string{"/usr/sbin/nginx", "/usr/bin/nginx", "/sbin/nginx"} {
		if _, err := os.Stat(name); err == nil {
			return
		}
	}
	if os.Getenv("SUI_REQUIRE_NGINX_TEST") != "" {
		t.Fatal("nginx is not installed")
	}
	t.Skip("nginx is not installed")
}

func testWebsiteTransport(t *testing.T, kind, mode string, reality bool, paths ...string) {
	t.Helper()
	state, port := t.TempDir(), freeV2Port(t)
	factory, roots := resourceCertificateFactory(t)
	bundle := factory("node.example.com", 1, time.Now().Add(time.Hour))
	meta, err := nodecert.Install(state, bundle, "node.example.com", roots)
	requireNodeTestSuccess(t, err)
	runtime := NewCoreRuntimeWithState(state)
	t.Cleanup(func() { _ = runtime.Close() })
	transport := websiteTestTransport(mode, paths)
	server, client := websiteProxyOptions(kind, port, transport)
	server["tls"] = map[string]any{"enabled": true, "server_name": "node.example.com", "certificate_path": meta.CertificatePath, "key_path": meta.KeyPath}
	client["tls"] = map[string]any{"enabled": true, "server_name": "node.example.com", "certificate": bundle.Certificate}
	if reality {
		configureWebsiteReality(t, server["tls"].(map[string]any), client["tls"].(map[string]any), mode)
	}
	config, err := json.Marshal(map[string]any{
		nodewebsite.ConfigKey: nodewebsite.Settings{Domain: "node.example.com", CertificatePath: meta.CertificatePath, KeyPath: meta.KeyPath},
		"inbounds":            []any{server}, "outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
	})
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, runtime.ApplySafe(config))
	if !reality {
		assertWebsiteCertificateReported(t, runtime)
	}
	runtime.ipRuntime.SetUsers(map[ipruntime.Identity]string{{Inbound: "access", User: "user"}: "client"})
	runtime.ipRuntime.SetEnabled(true)
	assertWebsitePage(t, port, &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "node.example.com"})
	proxy := core.NewCore()
	t.Cleanup(func() { _ = proxy.Stop() })
	clientConfig, err := json.Marshal(map[string]any{"outbounds": []any{client}})
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, proxy.Start(clientConfig))
	outbound, exists := proxy.GetInstance().Outbound().Outbound("access")
	if !exists {
		t.Fatal("missing proxy outbound")
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "authenticated") }))
	t.Cleanup(backend.Close)
	fetch := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return outbound.DialContext(ctx, network, M.ParseSocksaddr(address))
	}}
	t.Cleanup(fetch.CloseIdleConnections)
	response, err := (&http.Client{Transport: fetch, Timeout: 5 * time.Second}).Get(backend.URL)
	requireNodeTestSuccess(t, err)
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	requireNodeTestSuccess(t, err)
	if string(body) != "authenticated" {
		t.Fatal("website frontend broke authenticated proxy traffic")
	}
	assertWebsiteSource(t, runtime)
}

func websiteTestTransport(mode string, paths []string) map[string]any {
	field, path := "path", "/connect"
	if mode == "grpc" {
		field, path = "service_name", "connect"
	}
	if len(paths) > 0 {
		path = paths[0]
	}
	return map[string]any{"type": mode, field: path}
}

func assertWebsiteCertificateReported(t *testing.T, runtime *CoreRuntime) {
	t.Helper()
	statuses := runtime.Certificates()
	if len(statuses) != 1 || statuses[0].Inbound != "access" || statuses[0].ServerName != "node.example.com" || statuses[0].State != "ready" || statuses[0].SHA256 == "" {
		t.Fatalf("applied nginx certificate was not reported for subscription publication: %+v", statuses)
	}
}

func configureWebsiteReality(t *testing.T, server, client map[string]any, mode string) {
	t.Helper()
	delete(server, "certificate_path")
	delete(server, "key_path")
	delete(client, "certificate")
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	requireNodeTestSuccess(t, err)
	server["reality"] = map[string]any{"enabled": true, "private_key": base64.RawURLEncoding.EncodeToString(key.Bytes()),
		"short_id": []string{"0011223344556677"}, "handshake": map[string]any{"server": "node.example.com", "server_port": 443}}
	client["reality"] = map[string]any{"enabled": true, "public_key": base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), "short_id": "0011223344556677"}
	client["utls"] = map[string]any{"enabled": true, "fingerprint": "chrome"}
	protocol := "http/1.1"
	if mode == "http" || mode == "grpc" {
		protocol = "h2"
	}
	server["alpn"], client["alpn"] = []string{protocol}, []string{protocol}
}

func websiteProxyOptions(kind string, port int, transport map[string]any) (map[string]any, map[string]any) {
	user := map[string]any{"name": "user"}
	server := map[string]any{"type": kind, "tag": "access", "listen": "127.0.0.1", "listen_port": port, "users": []any{user}, "transport": transport}
	client := map[string]any{"type": kind, "tag": "access", "server": "127.0.0.1", "server_port": port, "inet4_bind_address": "127.0.0.2", "transport": transport}
	if kind == "trojan" {
		user["password"], client["password"] = "test-only", "test-only"
	} else {
		user["uuid"], client["uuid"] = "11111111-1111-4111-8111-111111111111", "11111111-1111-4111-8111-111111111111"
	}
	if kind == "vmess" {
		client["security"] = "auto"
	}
	return server, client
}

func assertWebsitePage(t *testing.T, port int, config *tls.Config) {
	t.Helper()
	transport := &http.Transport{TLSClientConfig: config}
	defer transport.CloseIdleConnections()
	response, err := (&http.Client{Transport: transport, Timeout: 3 * time.Second}).Get("https://127.0.0.1:" + strconv.Itoa(port))
	requireNodeTestSuccess(t, err)
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	requireNodeTestSuccess(t, err)
	if response.StatusCode != http.StatusOK || string(body) != nodewebsite.ComingSoon {
		t.Fatal("website response differs")
	}
}

func assertWebsiteSource(t *testing.T, runtime *CoreRuntime) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		entries := runtime.ipRuntime.Report("local").Snapshot.Entries
		if len(entries) == 1 && entries[0].Address == netip.MustParseAddr("127.0.0.2") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("managed website lost verified client source: %+v", entries)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
