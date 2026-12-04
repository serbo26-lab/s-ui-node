package shadowtls

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"strconv"
	"testing"

	"github.com/alireza0/s-ui/core/connectionpolicy"
	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/common/listener"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/auth"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
)

type recordingRouter struct {
	adapter.Router
	ctx      context.Context
	metadata adapter.InboundContext
}

func (r *recordingRouter) RouteConnectionEx(ctx context.Context, _ net.Conn, metadata adapter.InboundContext, _ N.CloseHandlerFunc) {
	r.ctx, r.metadata = ctx, metadata
}

type physicalConn struct {
	net.Conn
	source, destination netip.AddrPort
}

func (c *physicalConn) RemoteAddr() net.Addr { return net.TCPAddrFromAddrPort(c.source) }
func (c *physicalConn) LocalAddr() net.Addr  { return net.TCPAddrFromAddrPort(c.destination) }

func TestVersionsKeepNativeConfigurationAndReferences(t *testing.T) {
	for _, version := range []int{0, 1, 2, 3} {
		t.Run(strconv.Itoa(version), func(t *testing.T) {
			var options option.ShadowTLSInboundOptions
			if err := json.Unmarshal([]byte(`{"password":"test-only","users":[{"name":"client/1","password":"test-only"}],"handshake":{"server":"127.0.0.1","server_port":443}}`), &options); err != nil {
				t.Fatal(err)
			}
			options.Version = version
			value, err := NewInbound(context.Background(), nil, log.NewNOPFactory().Logger(), "shadow", options)
			if err != nil {
				t.Fatal(err)
			}
			if value.Type() != C.TypeShadowTLS || value.Tag() != "shadow" {
				t.Fatal("local adapter changed the native inbound identity")
			}
		})
	}
	var options option.ShadowTLSInboundOptions
	if err := json.Unmarshal([]byte(`{"version":3,"users":[{"name":"client/1","password":"test-only"}],"handshake":{"server":"127.0.0.1","server_port":443,"detour":"default-handshake"},"handshake_for_server_name":{"node.example.com":{"server":"127.0.0.1","server_port":8443,"detour":"custom-handshake"}},"wildcard_sni":"authed","strict_mode":true}`), &options); err != nil {
		t.Fatal(err)
	}
	ctx := service.ContextWith[adapter.OutboundManager](context.Background(), &outboundManager{})
	value, err := NewInbound(ctx, nil, log.NewNOPFactory().Logger(), "shadow", options)
	if err != nil {
		t.Fatal(err)
	}
	references, _ := value.(*Inbound).References()
	if !reflect.DeepEqual(references, []string{"custom-handshake", "default-handshake"}) {
		t.Fatalf("native handshake detours were lost: %v", references)
	}
}

type outboundManager struct{ adapter.OutboundManager }

func TestPrivateIngressRejectsUnplannedPeerBeforeReadingShadowTLS(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	defer left.Close()
	private := netip.MustParseAddrPort("127.0.0.1:23456")
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "shadow", Ingress: private}})
	if err != nil {
		t.Fatal(err)
	}
	h := &Inbound{Adapter: inbound.NewAdapter(C.TypeShadowTLS, "shadow")}
	conn := &physicalConn{Conn: left, source: netip.MustParseAddrPort("127.0.0.2:12345"), destination: private}
	var closed error
	h.NewConnection(ingressproxy.WithPolicy(context.Background(), policy), conn, adapter.InboundContext{}, func(err error) { closed = err })
	if !errors.Is(closed, ingressproxy.ErrScope) {
		t.Fatalf("private ShadowTLS accepted an unplanned peer: %v", closed)
	}
}

func TestAuthenticatedDetourKeepsPhysicalSourceAndEndsHandshakePermission(t *testing.T) {
	physical := netip.MustParseAddrPort("192.0.2.77:12345")
	target := netip.MustParseAddrPort("127.0.0.1:23456")
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "shadow", Handshake: []netip.AddrPort{target}}})
	if err != nil {
		t.Fatal(err)
	}
	conn := &physicalConn{source: physical, destination: netip.MustParseAddrPort("192.0.2.1:443")}
	ctx := ingressproxy.WithPolicy(context.Background(), policy)
	metadata := adapter.InboundContext{}
	ctx, connValue, err := connectionpolicy.BindIngress(ctx, "shadow", conn, &metadata)
	if err != nil {
		t.Fatal(err)
	}
	router := &recordingRouter{}
	logger := log.NewNOPFactory().Logger()
	h := &Inbound{Adapter: inbound.NewAdapter(C.TypeShadowTLS, "shadow"), router: router, logger: logger,
		listener: listener.New(listener.Options{Context: ctx, Logger: logger, Listen: option.ListenOptions{Detour: "vpn"}})}
	ctx = auth.ContextWithUser(ctx, "client/1")
	(*inboundHandler)(h).NewConnectionEx(ctx, connValue, metadata.Source, M.Socksaddr{}, nil)
	if router.metadata.Source != metadata.Source || router.metadata.User != "client/1" || router.metadata.InboundDetour != "vpn" {
		t.Fatalf("authenticated detour lost source, user or pairing: %+v", router.metadata)
	}
	if provider := connectionpolicy.Source(router.ctx); provider == nil || provider() != physical.Addr() {
		t.Fatal("authenticated detour lost its verified IP-control source")
	}
	forward, err := ingressproxy.NewOutbound(ctx, nil, logger, "handshake", ingressproxy.Options{Target: target})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := forward.DialContext(router.ctx, N.NetworkTCP, M.Socksaddr{Addr: target.Addr(), Port: target.Port()}); !errors.Is(err, ingressproxy.ErrScope) {
		t.Fatalf("authenticated client reused the private handshake permission: %v", err)
	}
}
