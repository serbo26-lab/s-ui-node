//go:build with_utls && with_quic

package nodeagent

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	ipruntime "github.com/alireza0/s-ui/antiabuse/runtime"
	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/nodecert"
	"github.com/alireza0/s-ui/nodewebsite"
	M "github.com/sagernet/sing/common/metadata"
)

// Shared sites listen on [::] with ipv6only=off. Checking 127.0.0.1:0
// misses IPv6-only listeners and puts the test port back into the ephemeral
// pool used by concurrent packages. Hold the dual-stack socket through
// fixture setup, below the default Linux ephemeral range on CI.
func reserveSharedWebsitePort(t *testing.T) (int, func()) {
	t.Helper()
	const first = 16384
	const count = 32768 - first
	offset, err := rand.Int(rand.Reader, big.NewInt(count))
	requireNodeTestSuccess(t, err)
	for i := 0; i < 32; i++ {
		port := first + (int(offset.Int64())+i)%count
		listener, err := net.Listen("tcp", net.JoinHostPort("::", strconv.Itoa(port)))
		if errors.Is(err, syscall.EADDRINUSE) {
			continue
		}
		requireNodeTestSuccess(t, err)
		release := sync.OnceFunc(func() { requireNodeTestSuccess(t, listener.Close()) })
		t.Cleanup(release)
		return port, release
	}
	t.Fatal("no free dual-stack website test port")
	return 0, nil
}

func TestSharedWebsitePortReservation(t *testing.T) {
	requireWebsiteBinary(t)
	port, release := reserveSharedWebsitePort(t)
	for _, host := range []string{"127.0.0.1", "::1"} {
		listener, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err == nil {
			_ = listener.Close()
			t.Fatalf("shared port still available on %s", host)
		}
		if !errors.Is(err, syscall.EADDRINUSE) {
			t.Fatal(err)
		}
	}
	release()
	listener, err := net.Listen("tcp", net.JoinHostPort("::", strconv.Itoa(port)))
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, listener.Close())
}

func TestSharedWebsiteCertificateReplacementKeepsCoreAndStream(t *testing.T) {
	requireWebsiteBinary(t)
	state := t.TempDir()
	port, releasePort := reserveSharedWebsitePort(t)
	factory, roots := resourceCertificateFactory(t)
	bundle := factory("node.example.com", 1, time.Now().Add(time.Hour))
	meta, err := nodecert.Install(state, bundle, "node.example.com", roots)
	requireNodeTestSuccess(t, err)
	settings := nodewebsite.Settings{Domain: "node.example.com", CertificatePath: "managed:primary", KeyPath: "managed:primary", PublicPort: uint16(port), Shared: []string{"access"}}
	server, client := sharedWebsiteEndpoint(t, settings, bundle.Certificate, "access", "trojan", "")
	runtime := NewCoreRuntimeWithState(state)
	t.Cleanup(func() { assertSharedWebsiteClose(t, runtime.Close) })
	runtime.SetCertificateResolver(func(string) (nodecert.Metadata, error) { return meta, nil })
	config, err := json.Marshal(map[string]any{nodewebsite.ConfigKey: settings, "inbounds": []any{server}, "outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}}})
	requireNodeTestSuccess(t, err)
	releasePort()
	requireNodeTestSuccess(t, runtime.ApplySafe(config))
	instance := runtime.core.GetInstance()
	master, err := os.ReadFile(filepath.Join(state, "website", "nginx.pid"))
	requireNodeTestSuccess(t, err)
	proxy := core.NewCore()
	t.Cleanup(func() { assertSharedWebsiteClose(t, proxy.Stop) })
	clientConfig, err := json.Marshal(map[string]any{"outbounds": []any{client}})
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, proxy.Start(clientConfig))
	outbound, exists := proxy.GetInstance().Outbound().Outbound("access")
	if !exists {
		t.Fatal("missing shared proxy outbound")
	}
	release := make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "before\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "after\n")
	}))
	t.Cleanup(backend.Close)
	t.Cleanup(finish)
	fetch := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return outbound.DialContext(ctx, network, M.ParseSocksaddr(address))
	}}
	t.Cleanup(fetch.CloseIdleConnections)
	response, err := (&http.Client{Transport: fetch, Timeout: 30 * time.Second}).Get(backend.URL)
	requireNodeTestSuccess(t, err)
	t.Cleanup(func() { _ = response.Body.Close() })
	reader := bufio.NewReader(response.Body)
	line, err := reader.ReadString('\n')
	requireNodeTestSuccess(t, err)
	if line != "before\n" {
		t.Fatal("shared stream did not start")
	}
	newBundle := factory("node.example.com", 2, time.Now().Add(time.Hour))
	newMeta, err := nodecert.Install(state, newBundle, "node.example.com", roots)
	requireNodeTestSuccess(t, err)
	runtime.SetCertificateResolver(func(string) (nodecert.Metadata, error) { return newMeta, nil })
	requireNodeTestSuccess(t, runtime.ApplySafe(config))
	tlsSettings := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: settings.Domain}
	assertSharedWebsiteLeaf(t, port, tlsSettings, newMeta.SHA256)
	currentMaster, err := os.ReadFile(filepath.Join(state, "website", "nginx.pid"))
	requireNodeTestSuccess(t, err)
	if runtime.core.GetInstance() != instance || string(currentMaster) != string(master) {
		t.Fatal("certificate replacement restarted the core or nginx master")
	}
	finish()
	line, err = reader.ReadString('\n')
	requireNodeTestSuccess(t, err)
	if line != "after\n" {
		t.Fatal("certificate replacement interrupted the shared stream")
	}
	wrongBundle := factory("other.example.com", 3, time.Now().Add(time.Hour))
	wrongMeta, err := nodecert.Install(state, wrongBundle, "other.example.com", roots)
	requireNodeTestSuccess(t, err)
	runtime.SetCertificateResolver(func(string) (nodecert.Metadata, error) { return wrongMeta, nil })
	if err := runtime.ApplySafe(config); err == nil {
		t.Fatal("website accepted a certificate for another domain")
	}
	assertSharedWebsiteLeaf(t, port, tlsSettings, newMeta.SHA256)
	if runtime.core.GetInstance() != instance {
		t.Fatal("a rejected certificate replaced the working core")
	}
}

func assertSharedWebsiteLeaf(t *testing.T, port int, config *tls.Config, expected string) {
	t.Helper()
	connection, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), config)
	requireNodeTestSuccess(t, err)
	defer connection.Close()
	certificates := connection.ConnectionState().PeerCertificates
	if len(certificates) == 0 {
		t.Fatal("shared listener has no TLS certificate")
	}
	digest := sha256.Sum256(certificates[0].Raw)
	if hex.EncodeToString(digest[:]) != expected {
		t.Fatal("shared listener did not activate the expected certificate")
	}
}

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
	state := t.TempDir()
	port, releasePort := reserveSharedWebsitePort(t)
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
	releasePort()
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
