package nodes

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodehost"
	"golang.org/x/crypto/ssh"
)

func poolFixture(t *testing.T) (model.Node, model.NodeInstallation) {
	t.Helper()
	_, node, _ := fixture(t)
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	install := model.NodeInstallation{HostProtocol: 1, NodeId: node.Id, PrivateKey: "fixture-sealed-key", HostKey: "fixture-pin", OwnerID: strings.Repeat("a", 32)}
	if err := newControlIdentity(&node, &install); err != nil {
		t.Fatal(err)
	}
	return node, install
}

func poolSSHFixture(t *testing.T, target string, count *atomic.Int32) func(context.Context, *model.NodeInstallation, string) (*ssh.Client, error) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var connections []net.Conn
	t.Cleanup(func() {
		listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range connections {
			conn.Close()
		}
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections = append(connections, conn)
			mu.Unlock()
			go func() {
				server, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					conn.Close()
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(requests)
				for channel := range channels {
					if channel.ChannelType() != "session" {
						channel.Reject(ssh.Prohibited, "fixture requires exec")
						continue
					}
					go proxyFixtureChannel(channel, target)
				}
			}()
		}
	}()
	return func(ctx context.Context, _ *model.NodeInstallation, _ string) (*ssh.Client, error) {
		count.Add(1)
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
		if err != nil {
			return nil, err
		}
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		client, channels, requests, err := ssh.NewClientConn(conn, listener.Addr().String(), &ssh.ClientConfig{User: "fixture", HostKeyCallback: ssh.FixedHostKey(signer.PublicKey())})
		if err != nil {
			stop()
			conn.Close()
			return nil, err
		}
		result := ssh.NewClient(client, channels, requests)
		go func() { _ = result.Wait(); stop() }()
		return result, nil
	}
}

func proxyFixtureChannel(incoming ssh.NewChannel, target string) {
	channel, requests, err := incoming.Accept()
	if err != nil {
		return
	}
	defer channel.Close()
	request, ok := <-requests
	if !ok {
		return
	}
	var command struct{ Command string }
	if request.Type != "exec" || ssh.Unmarshal(request.Payload, &command) != nil || command.Command != nodehost.Prefix+"control" {
		request.Reply(false, nil)
		return
	}
	remote, err := net.DialTimeout("tcp", target, time.Second)
	if err != nil {
		request.Reply(false, nil)
		return
	}
	defer remote.Close()
	request.Reply(true, nil)
	go ssh.DiscardRequests(requests)
	go func() { _, _ = io.Copy(remote, channel); _ = remote.(*net.TCPConn).CloseWrite() }()
	_, _ = io.Copy(channel, remote)
}

func TestControlPoolReusesSSHAndHTTPAcrossRequestsAndCancellation(t *testing.T) {
	node, install := poolFixture(t)
	certificate, err := openSecret(install.ServerCertificate)
	if err != nil {
		t.Fatal(err)
	}
	key, err := openSecret(install.ServerKey)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair([]byte(certificate), []byte(key))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM([]byte(node.ControlCA))
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "fixture response") }))
	var httpConnections atomic.Int32
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			httpConnections.Add(1)
		}
	}
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert}
	server.StartTLS()
	defer server.Close()
	node.Address = server.URL
	var dials atomic.Int32
	pool := newControlPool(t.Context(), poolSSHFixture(t, server.Listener.Addr().String(), &dials))
	defer pool.close()
	request, cancel := context.WithCancel(t.Context())
	first, err := pool.get(request, node, install)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	for i := 0; i < 4; i++ {
		entry, err := pool.get(t.Context(), node, install)
		if err != nil {
			t.Fatal(err)
		}
		if entry.client != first.client {
			t.Fatal("HTTP transport was recreated")
		}
		response, err := entry.client.Get(node.Address)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || string(body) != "fixture response" {
			t.Fatal("stdio TLS response failed", err)
		}
	}
	if dials.Load() != 1 {
		t.Fatalf("opened %d SSH connections", dials.Load())
	}
	if httpConnections.Load() != 1 {
		t.Fatal("sequential requests did not reuse the TLS connection")
	}
	if _, err := pool.get(t.Context(), node, install); err != nil {
		t.Fatal(err)
	}
	node.ManagementGeneration++
	next, err := pool.get(t.Context(), node, install)
	if err != nil {
		t.Fatal(err)
	}
	if next == first || dials.Load() != 2 {
		t.Fatal("new management generation reused old connection")
	}
	closed := make(chan struct{})
	go func() { _ = first.ssh.Wait(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("old generation remains connected")
	}
}

func TestControlPoolSharesConcurrentSetupAndHonorsCallerCancellation(t *testing.T) {
	node, install := poolFixture(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var dials atomic.Int32
	pool := newControlPool(t.Context(), func(ctx context.Context, _ *model.NodeInstallation, _ string) (*ssh.Client, error) {
		dials.Add(1)
		close(entered)
		select {
		case <-release:
			return nil, errors.New("fixture offline")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	defer pool.close()
	request, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := pool.get(request, node, install); done <- err }()
	<-entered
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("request cancellation waited on shared handshake")
	}
	go func() { _, err := pool.get(t.Context(), node, install); done <- err }()
	close(release)
	if err := <-done; err == nil {
		t.Fatal("fixture connection unexpectedly succeeded")
	}
	if dials.Load() != 1 {
		t.Fatal("concurrent setup duplicated SSH authentication")
	}
	if _, err := pool.get(t.Context(), node, install); !errors.Is(err, errControlBackoff) {
		t.Fatal("failed connection retried without backoff", err)
	}
}

func TestControlConnectionIdentityTracksCredentialsAndTarget(t *testing.T) {
	node, install := poolFixture(t)
	initial := connectionIdentity(node, install)
	for _, change := range []func(*model.Node, *model.NodeInstallation){
		func(n *model.Node, _ *model.NodeInstallation) { n.ControlCA += "changed" },
		func(n *model.Node, _ *model.NodeInstallation) { n.ControlCertificate += "changed" },
		func(n *model.Node, _ *model.NodeInstallation) { n.ControlKey += "changed" },
		func(n *model.Node, _ *model.NodeInstallation) { n.ControlEpoch += "changed" },
		func(_ *model.Node, i *model.NodeInstallation) { i.IP = "192.0.2.9" },
		func(_ *model.Node, i *model.NodeInstallation) { i.SSHPort++ },
		func(_ *model.Node, i *model.NodeInstallation) { i.SSHUser += "changed" },
		func(_ *model.Node, i *model.NodeInstallation) { i.HostKey += "changed" },
		func(_ *model.Node, i *model.NodeInstallation) { i.PrivateKey += "changed" },
	} {
		n, i := node, install
		change(&n, &i)
		if connectionIdentity(n, i) == initial {
			t.Fatal("changed connection boundary reused identity")
		}
	}
	node.Name += "renamed"
	if connectionIdentity(node, install) != initial {
		t.Fatal("display-only change invalidated connection")
	}
}

func TestControlPoolLifecycleAndImportSuspension(t *testing.T) {
	stop := startControlConnections(t.Context())
	defer func() { stop(); startControlConnections(context.Background()) }()
	first, err := currentControlPool()
	if err != nil {
		t.Fatal(err)
	}
	resume := SuspendControlConnections()
	if _, err := currentControlPool(); !errors.Is(err, errControlStopped) {
		t.Fatal("control reconnected during import")
	}
	resume()
	resume()
	second, err := currentControlPool()
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("import reused old pool")
	}
	first.mu.Lock()
	closed := first.closed
	first.mu.Unlock()
	if !closed {
		t.Fatal("import left old pool open")
	}
	stop()
	second.mu.Lock()
	closed = second.closed
	second.mu.Unlock()
	if !closed {
		t.Fatal("application stop left pool open")
	}
}
