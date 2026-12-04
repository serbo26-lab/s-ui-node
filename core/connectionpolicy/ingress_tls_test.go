package connectionpolicy

import (
	"context"
	stdtls "crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/tls"
	M "github.com/sagernet/sing/common/metadata"
)

type captureIngressTLS struct {
	tls.ServerConfig
	handshake func(context.Context, net.Conn) (tls.Conn, error)
}

func (*captureIngressTLS) HandshakeTimeout() time.Duration { return time.Second }
func (c *captureIngressTLS) Clone() tls.Config             { return c }
func (c *captureIngressTLS) ServerHandshake(ctx context.Context, conn net.Conn) (tls.Conn, error) {
	return c.handshake(ctx, conn)
}

type capturedIngressTLSConn struct{ net.Conn }

func (c capturedIngressTLSConn) NetConn() net.Conn                    { return c.Conn }
func (capturedIngressTLSConn) HandshakeContext(context.Context) error { return nil }
func (capturedIngressTLSConn) ConnectionState() stdtls.ConnectionState {
	return stdtls.ConnectionState{HandshakeComplete: true, Version: stdtls.VersionTLS13}
}

func (c *physicalIngressConn) Close() error {
	if c.Conn == nil {
		return nil
	}
	return c.Conn.Close()
}

func TestManagedIngressTLSOnlyWrapsExactNodeOrigins(t *testing.T) {
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "managed"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := ingressproxy.WithPolicy(context.Background(), policy)
	config := &captureIngressTLS{}
	if ManagedIngressTLS(context.Background(), "managed", config) != config || ManagedIngressTLS(ctx, "other", config) != config {
		t.Fatal("an unmanaged TLS configuration was wrapped")
	}
	if ManagedIngressTLS(ctx, "managed", nil) != nil {
		t.Fatal("a nil TLS configuration was enabled")
	}
	wrapped := ManagedIngressTLS(ctx, "managed", config)
	if managedTLSTag(wrapped) != "managed" || managedTLSTag(wrapped.Clone().(tls.ServerConfig)) != "managed" {
		t.Fatal("managed origin was lost while cloning native TLS settings")
	}
}

func TestManagedIngressTLSConsumesPrivateHeaderBeforeNativeHandshake(t *testing.T) {
	for _, ipv6 := range []bool{false, true} {
		testManagedPrivateHeader(t, ipv6)
	}
}

func testManagedPrivateHeader(t *testing.T, ipv6 bool) {
	t.Helper()
	physical := netip.MustParseAddrPort("192.0.2.77:12345")
	if ipv6 {
		physical = netip.MustParseAddrPort("[2001:db8::77]:12345")
	}
	private := netip.MustParseAddrPort("127.0.0.1:31001")
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "web", Ingress: private,
		Handshake: []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:31002")}}})
	if err != nil {
		t.Fatal(err)
	}
	left, right := net.Pipe()
	conn := &physicalIngressConn{Conn: left, source: netip.MustParseAddrPort("127.0.0.1:32000"), destination: private}
	endpoints := ingressproxy.Endpoints{Source: physical, Destination: netip.MustParseAddrPort("192.0.2.1:443")}
	if ipv6 {
		endpoints.Destination = netip.MustParseAddrPort("[2001:db8::1]:443")
	}
	done := make(chan error, 1)
	go func() {
		defer right.Close()
		if err := ingressproxy.Write(right, endpoints); err != nil {
			done <- err
			return
		}
		_, err := io.WriteString(right, "TLS hello")
		done <- err
	}()
	config := &captureIngressTLS{handshake: func(ctx context.Context, actual net.Conn) (tls.Conn, error) {
		if source, ok := ingressproxy.SourceFor(ctx, "web"); !ok || source != physical {
			t.Error("the background TLS callback lost its physical origin")
		}
		if M.SocksaddrFromNet(actual.RemoteAddr()).Port != physical.Port() {
			t.Error("native TLS lost the source port")
		}
		var hello [9]byte
		if _, err := io.ReadFull(actual, hello[:]); err != nil || string(hello[:]) != "TLS hello" {
			t.Error("private framing reached the native TLS implementation", err)
		}
		return capturedIngressTLSConn{actual}, nil
	}}
	wrapped := ManagedIngressTLS(ingressproxy.WithPolicy(context.Background(), policy), "web", config)
	actual, err := wrapped.(tls.ServerConfigCompat).ServerHandshake(context.Background(), conn)
	if err != nil || M.SocksaddrFromNet(actual.RemoteAddr()).Addr != physical.Addr() {
		t.Fatal("native TLS did not return the authenticated physical endpoint", err)
	}
	left.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestManagedTransportMetadataIgnoresSpoofedRoutingSource(t *testing.T) {
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "web", Detour: "other"}, {Tag: "other"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := ingressproxy.WithPolicy(context.Background(), policy)
	physical := netip.MustParseAddrPort("192.0.2.77:12345")
	ctx = withTransportIngress(ctx, "web", func() ingressproxy.Endpoints {
		return ingressproxy.Endpoints{Source: physical, Destination: netip.MustParseAddrPort("192.0.2.1:443")}
	})
	metadata := adapter.InboundContext{Source: M.ParseSocksaddr("198.51.100.77:23456")}
	bound, err := BindTransportIngress(ctx, "web", &metadata)
	if err != nil || metadata.Source.Addr != physical.Addr() || metadata.Source.Port != physical.Port() || Source(bound)() != physical.Addr() {
		t.Fatal("HTTP/gRPC metadata replaced the verified private ingress", err)
	}
	if ingressproxy.Forwarding(bound) {
		t.Fatal("authenticated transport inherited private forwarding permissions")
	}
	if source, ok := ingressproxy.SourceFor(bound, "web"); !ok || source != physical {
		t.Fatal("authenticated transport cannot preserve its source through a native inbound detour")
	}
	_, injected, err := BindInjectedIngress(AuthenticatedDetour(bound, "web"), "other", &metadata)
	if err != nil || !injected || metadata.Source != M.ParseSocksaddr("192.0.2.77:12345") {
		t.Fatal("a planned authenticated transport detour lost its sealed physical source", err)
	}
	if _, err := BindTransportIngress(ctx, "other", &metadata); !errors.Is(err, ingressproxy.ErrScope) {
		t.Fatal("another managed tag accepted this transport's socket")
	}
	if _, err := BindTransportIngress(ingressproxy.WithPolicy(context.Background(), policy), "web", &metadata); !errors.Is(err, ingressproxy.ErrScope) {
		t.Fatal("a managed transport accepted unverified HTTP metadata")
	}
	before := metadata.Source
	if _, err := BindTransportIngress(ctx, "unmanaged", &metadata); err != nil || metadata.Source != before {
		t.Fatal("ordinary transport metadata was changed", err)
	}
}

func TestManagedTLSRejectsWrongPhysicalListenerBeforeNativeTLS(t *testing.T) {
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "web", Ingress: netip.MustParseAddrPort("127.0.0.1:31001")}})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	config := &captureIngressTLS{handshake: func(context.Context, net.Conn) (tls.Conn, error) { called = true; return nil, nil }}
	wrapped := ManagedIngressTLS(ingressproxy.WithPolicy(context.Background(), policy), "web", config)
	conn := &physicalIngressConn{source: netip.MustParseAddrPort("127.0.0.1:32000"), destination: netip.MustParseAddrPort("127.0.0.1:31002")}
	if _, err := wrapped.Server(conn); !errors.Is(err, ingressproxy.ErrScope) || called {
		t.Fatal("an unrelated physical listener entered native TLS", err)
	}
}

func TestManagedTLSKeepsCallerDeadlineAndCoreCancellation(t *testing.T) {
	for _, coreCancellation := range []bool{false, true} {
		policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "web"}})
		if err != nil {
			t.Fatal(err)
		}
		boot, cancelCore := context.WithCancel(ingressproxy.WithPolicy(context.Background(), policy))
		caller, cancelCaller := context.WithTimeout(context.Background(), 20*time.Millisecond)
		if coreCancellation {
			cancelCaller()
			caller, cancelCaller = context.WithTimeout(context.Background(), time.Second)
		}
		entered := make(chan struct{})
		config := &captureIngressTLS{handshake: func(ctx context.Context, _ net.Conn) (tls.Conn, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		wrapped := ManagedIngressTLS(boot, "web", config)
		done := make(chan error, 1)
		go func() {
			_, err := wrapped.(tls.ServerConfigCompat).ServerHandshake(caller, &physicalIngressConn{
				source: netip.MustParseAddrPort("192.0.2.77:12345"), destination: netip.MustParseAddrPort("192.0.2.1:443"),
			})
			done <- err
		}()
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("native TLS callback was not entered")
		}
		if coreCancellation {
			cancelCore()
		}
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("TLS cancellation was lost", err)
			}
		case <-time.After(time.Second):
			t.Fatal("TLS ignored cancellation or the caller deadline")
		}
		cancelCaller()
		cancelCore()
	}
}
