package connectionpolicy

import (
	"context"
	stdtls "crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/tls"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/transport/v2raygrpc"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"golang.org/x/net/http2"
)

type transportIngressResult struct {
	source M.Socksaddr
	err    error
}

type captureTransportIngress struct{ result chan transportIngressResult }

func (h captureTransportIngress) NewConnectionEx(ctx context.Context, conn net.Conn, source, _ M.Socksaddr, onClose N.CloseHandlerFunc) {
	metadata := adapter.InboundContext{Source: source}
	_, err := BindTransportIngress(ctx, "web", &metadata)
	h.result <- transportIngressResult{metadata.Source, err}
	_ = conn.Close()
	if onClose != nil {
		onClose(err)
	}
}

func nativeIngressTLS(t *testing.T) (tls.ServerConfig, *stdtls.Config) {
	t.Helper()
	fixture := httptest.NewTLSServer(nil)
	certificate := fixture.TLS.Certificates[0]
	fixture.Close()
	key, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	server, err := tls.NewServer(context.Background(), log.NewNOPFactory().Logger(), option.InboundTLSOptions{
		Enabled: true, ALPN: []string{"h2", "http/1.1"},
		Certificate: []string{string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}))},
		Key:         []string{string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	return server, &stdtls.Config{RootCAs: roots, ServerName: "example.com", MinVersion: stdtls.VersionTLS12}
}

func ingressTransportContext(t *testing.T, listener net.Listener) context.Context {
	t.Helper()
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "web", Ingress: listener.Addr().(*net.TCPAddr).AddrPort()}})
	if err != nil {
		t.Fatal(err)
	}
	return ingressproxy.WithPolicy(WithGuard(context.Background(), rejectingGuard{}), policy)
}

func ingressTransportDial(ctx context.Context, address string, config *stdtls.Config) (net.Conn, error) {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := ingressproxy.Write(conn, ingressproxy.Endpoints{Source: netip.MustParseAddrPort("192.0.2.77:12345"), Destination: netip.MustParseAddrPort("192.0.2.1:443")}); err != nil {
		conn.Close()
		return nil, err
	}
	secure := stdtls.Client(conn, config)
	if err := secure.HandshakeContext(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return secure, nil
}

func TestManagedWebTransportRestoresSourceAfterNativeLazyTLS(t *testing.T) {
	for _, variant := range []struct {
		name, kind string
		h2         bool
	}{
		{"HTTP1", "http", false}, {"HTTP2", "http", true}, {"WebSocket", "ws", false}, {"HTTPUpgrade", "httpupgrade", false},
	} {
		t.Run(variant.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			server, client := nativeIngressTLS(t)
			ctx := ingressTransportContext(t, listener)
			result := make(chan transportIngressResult, 1)
			transport, err := NewServerTransport(ctx, log.NewNOPFactory().Logger(), option.V2RayTransportOptions{Type: variant.kind,
				HTTPOptions: option.V2RayHTTPOptions{Path: "/route"}, WebsocketOptions: option.V2RayWebsocketOptions{Path: "/route"},
				HTTPUpgradeOptions: option.V2RayHTTPUpgradeOptions{Path: "/route"}}, ManagedIngressTLS(ctx, "web", server), captureTransportIngress{result})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = transport.Close() })
			go func() { _ = transport.Serve(listener) }()
			client.NextProtos = []string{"http/1.1"}
			httpClient := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
				DialTLSContext: func(ctx context.Context, _, address string) (net.Conn, error) {
					return ingressTransportDial(ctx, address, client)
				},
			}}
			if variant.h2 {
				client.NextProtos = []string{"h2"}
				httpClient.Transport = &http2.Transport{DialTLS: func(_, address string, _ *stdtls.Config) (net.Conn, error) {
					return ingressTransportDial(context.Background(), address, client)
				}}
			}
			t.Cleanup(httpClient.CloseIdleConnections)
			request := ingressTransportRequest(t, variant.kind, listener.Addr().String())
			response, err := httpClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, response.Body)
			response.Body.Close()
			select {
			case got := <-result:
				if got.err != nil || got.source != M.ParseSocksaddr("192.0.2.77:12345") {
					t.Fatal("transport trusted routing headers or lost the original socket", got)
				}
			case <-time.After(time.Second):
				t.Fatal("native transport did not deliver the authenticated source")
			}
		})
	}
}

func ingressTransportRequest(t *testing.T, kind, address string) *http.Request {
	t.Helper()
	method := http.MethodGet
	if kind == "http" {
		method = http.MethodPost
	}
	request, err := http.NewRequest(method, "https://"+address+"/route", strings.NewReader("probe"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Forwarded-For", "198.51.100.77")
	if kind != "http" {
		request.Header.Set("Connection", "Upgrade")
		request.Header.Set("Upgrade", "websocket")
		if kind == "ws" {
			request.Header.Set("Sec-WebSocket-Version", "13")
			request.Header.Set("Sec-WebSocket-Key", "MDEyMzQ1Njc4OWFiY2RlZg==")
		}
	}
	return request
}

func TestManagedGRPCCredentialsRestoreSourceBeforeBackgroundTLS(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	server, client := nativeIngressTLS(t)
	ctx := ingressTransportContext(t, listener)
	credentials := v2raygrpc.NewTLSTransportCredentials(ManagedIngressTLS(ctx, "web", server))
	result := make(chan transportIngressResult, 1)
	go func() {
		raw, err := listener.Accept()
		if err != nil {
			result <- transportIngressResult{err: err}
			return
		}
		defer raw.Close()
		conn, _, err := credentials.ServerHandshake(raw)
		if err != nil {
			result <- transportIngressResult{err: err}
			return
		}
		result <- transportIngressResult{source: M.SocksaddrFromNet(conn.RemoteAddr())}
	}()
	client.NextProtos = []string{"h2"}
	conn, err := ingressTransportDial(context.Background(), listener.Addr().String(), client)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	select {
	case got := <-result:
		if got.err != nil || got.source != M.ParseSocksaddr("192.0.2.77:12345") {
			t.Fatal("native gRPC credentials lost the managed source", got)
		}
	case <-time.After(time.Second):
		t.Fatal("native gRPC handshake did not finish")
	}
}
