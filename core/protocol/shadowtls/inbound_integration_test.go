package shadowtls_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/alireza0/s-ui/logger"
	"github.com/op/go-logging"
)

type proxyListener struct{ net.Listener }

type proxyConn struct {
	net.Conn
	source netip.AddrPort
}

func (c *proxyConn) RemoteAddr() net.Addr { return net.TCPAddrFromAddrPort(c.source) }

func (l *proxyListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	endpoints, err := ingressproxy.Read(conn)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &proxyConn{Conn: conn, source: endpoints.Source}, nil
}

func TestOrdinaryHTTPSRetainsSourceAcrossNativeShadowTLSFallback(t *testing.T) {
	logger.InitLogger(logging.CRITICAL)
	for _, http2 := range []bool{false, true} {
		t.Run(map[bool]string{false: "HTTP1", true: "HTTP2"}[http2], func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Observed-Peer", r.RemoteAddr)
				_, _ = io.WriteString(w, "Coming soon")
			}))
			server.Listener = &proxyListener{server.Listener}
			server.EnableHTTP2 = http2
			server.StartTLS()
			t.Cleanup(server.Close)
			target := server.Listener.Addr().(*net.TCPAddr).AddrPort()
			policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "shadow", Handshake: []netip.AddrPort{target}}})
			if err != nil {
				t.Fatal(err)
			}
			port := shadowPort(t)
			body, err := json.Marshal(map[string]any{
				"log": map[string]any{"level": "error"},
				"inbounds": []any{
					map[string]any{"type": "vless", "tag": "vpn", "users": []any{map[string]string{"name": "client/1", "uuid": "11111111-1111-4111-8111-111111111111"}}},
					map[string]any{"type": "shadowtls", "tag": "shadow", "version": 3, "listen": "127.0.0.1", "listen_port": port, "detour": "vpn",
						"users": []any{map[string]string{"name": "client/1", "password": "test-only"}}, "handshake": map[string]any{"server": "127.0.0.1", "server_port": target.Port(), "detour": "website-handshake"}},
				},
				"outbounds": []any{map[string]string{"type": "direct", "tag": "direct"}, map[string]any{"type": ingressproxy.OutboundType, "tag": "website-handshake", "target": target.String()}},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime := core.NewCoreWithContext(ingressproxy.WithPolicy(context.Background(), policy))
			if err := runtime.Start(body); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = runtime.Stop() })
			transport := server.Client().Transport.(*http.Transport).Clone()
			transport.ForceAttemptHTTP2 = http2
			transport.DialContext = (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}}).DialContext
			t.Cleanup(transport.CloseIdleConnections)
			response, err := (&http.Client{Transport: transport, Timeout: 5 * time.Second}).Get("https://127.0.0.1:" + strconv.Itoa(port))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			content, err := io.ReadAll(response.Body)
			if err != nil || response.StatusCode != http.StatusOK || string(content) != "Coming soon" {
				t.Fatalf("ordinary HTTPS was not served by the native fallback: %s %v", content, err)
			}
			observed, err := netip.ParseAddrPort(response.Header.Get("X-Observed-Peer"))
			if err != nil || observed.Addr() != netip.MustParseAddr("127.0.0.2") || http2 && response.ProtoMajor != 2 {
				t.Fatalf("physical source or negotiated HTTP protocol was lost: %s %s %v", observed, response.Proto, err)
			}
		})
	}
}

func shadowPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}
