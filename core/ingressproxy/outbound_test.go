package ingressproxy

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
)

type proxyResult struct {
	endpoints Endpoints
	payload   string
	err       error
}

func acceptProxy(listener net.Listener, result chan<- proxyResult) {
	conn, err := listener.Accept()
	if err != nil {
		result <- proxyResult{err: err}
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	endpoints, err := Read(conn)
	if err != nil {
		result <- proxyResult{err: err}
		return
	}
	var payload [12]byte
	_, err = io.ReadFull(conn, payload[:])
	result <- proxyResult{endpoints: endpoints, payload: string(payload[:]), err: err}
}

func bindPublic(t *testing.T, policy *Policy, tag string, endpoints ...Endpoints) context.Context {
	t.Helper()
	physical := testEndpoints(false)
	if len(endpoints) > 0 {
		physical = endpoints[0]
	}
	conn := &addressedConn{source: physical.Source, destination: physical.Destination}
	ctx, _, err := Bind(WithPolicy(context.Background(), policy), tag, conn)
	if err != nil {
		t.Fatal(err)
	}
	return ctx
}

func TestOutboundWritesVerifiedHeaderBeforeApplicationBytes(t *testing.T) {
	for _, test := range []struct {
		name           string
		fallback, ipv6 bool
	}{
		{"handshake IPv4", false, false}, {"fallback IPv4", true, false},
		{"handshake IPv6", false, true}, {"fallback IPv6", true, true},
	} {
		t.Run(test.name, func(t *testing.T) { testOutboundForwarding(t, test.fallback, test.ipv6) })
	}
}

func testOutboundForwarding(t *testing.T, fallback, ipv6 bool) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	target := listener.Addr().(*net.TCPAddr).AddrPort()
	origin := Origin{Tag: "native", Handshake: []netip.AddrPort{target}}
	if fallback {
		origin.Handshake, origin.Fallback = nil, []netip.AddrPort{target}
	}
	policy, err := NewPolicy([]Origin{origin})
	if err != nil {
		t.Fatal(err)
	}
	ctx := bindPublic(t, policy, origin.Tag, testEndpoints(ipv6))
	if fallback {
		ctx = Fallback(EndHandshake(ctx), origin.Tag, target)
	}
	out, err := NewOutbound(WithPolicy(context.Background(), policy), nil, nil, "private", Options{Target: target})
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan proxyResult, 1)
	go acceptProxy(listener, result)
	conn, err := out.DialContext(ctx, "tcp", M.Socksaddr{Addr: target.Addr(), Port: target.Port()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "client-hello"); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	conn.Close()
	select {
	case actual := <-result:
		if actual.err != nil || actual.endpoints != testEndpoints(ipv6) || actual.payload != "client-hello" {
			t.Fatal("private forwarding lost the physical endpoints or reordered bytes", actual)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("private forwarding did not finish")
	}
}

func TestOutboundRejectsUnboundChangedOrRetiredScope(t *testing.T) {
	target := netip.MustParseAddrPort("127.0.0.1:30001")
	other := netip.MustParseAddrPort("127.0.0.1:30002")
	origins := []Origin{
		{Tag: "native", Handshake: []netip.AddrPort{target}, Fallback: []netip.AddrPort{other}},
		{Tag: "other", Handshake: []netip.AddrPort{other}},
	}
	policy, err := NewPolicy(origins)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := NewPolicy(origins)
	if err != nil {
		t.Fatal(err)
	}
	out, err := NewOutbound(WithPolicy(context.Background(), policy), nil, nil, "private", Options{Target: target})
	if err != nil {
		t.Fatal(err)
	}
	ctx := bindPublic(t, policy, "native")
	destination := M.Socksaddr{Addr: target.Addr(), Port: target.Port()}
	tests := []struct {
		name        string
		ctx         context.Context
		network     string
		destination M.Socksaddr
	}{
		{"no physical binding", WithPolicy(context.Background(), policy), "tcp", destination},
		{"foreign policy", bindPublic(t, foreign, "native"), "tcp", destination},
		{"replaced context policy", WithPolicy(ctx, foreign), "tcp", destination},
		{"removed context policy", WithPolicy(ctx, nil), "tcp", destination},
		{"another origin", bindPublic(t, policy, "other"), "tcp", destination},
		{"handshake completed", EndHandshake(ctx), "tcp", destination},
		{"fallback before handshake completion", Fallback(ctx, "native", other), "tcp", destination},
		{"invalid fallback tag", Fallback(EndHandshake(ctx), "other", target), "tcp", destination},
		{"wrong destination", ctx, "tcp", M.Socksaddr{Addr: other.Addr(), Port: other.Port()}},
		{"missing destination", ctx, "tcp", M.Socksaddr{}},
		{"invalid destination address", ctx, "tcp", M.Socksaddr{Port: target.Port()}},
		{"domain destination", ctx, "tcp", M.Socksaddr{Fqdn: "node.example.com", Port: target.Port()}},
		{"mixed domain destination", ctx, "tcp", M.Socksaddr{Addr: target.Addr(), Fqdn: "node.example.com", Port: target.Port()}},
		{"packet network", ctx, "udp", destination},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			conn, err := out.DialContext(test.ctx, test.network, test.destination)
			if conn != nil {
				conn.Close()
			}
			if !errors.Is(err, ErrScope) {
				t.Fatal("untrusted scope reached a dial attempt", err)
			}
		})
	}
	if _, err := out.ListenPacket(ctx, destination); !errors.Is(err, ErrScope) {
		t.Fatal("private forwarding accepted packet traffic", err)
	}
}

func TestOutboundRequiresRuntimePolicyAndPrivateTarget(t *testing.T) {
	target := netip.MustParseAddrPort("127.0.0.1:30001")
	policy, err := NewPolicy([]Origin{{Tag: "native", Handshake: []netip.AddrPort{target}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewOutbound(context.Background(), nil, nil, "private", Options{Target: target}); !errors.Is(err, ErrScope) {
		t.Fatal("an ordinary core could create private forwarding", err)
	}
	for _, invalid := range []netip.AddrPort{{}, netip.MustParseAddrPort("192.0.2.77:443"), netip.MustParseAddrPort("127.0.0.1:30002"), netip.MustParseAddrPort("[::1]:30001")} {
		if _, err := NewOutbound(WithPolicy(context.Background(), policy), nil, nil, "private", Options{Target: invalid}); !errors.Is(err, ErrScope) {
			t.Fatal("an unplanned target was accepted", invalid, err)
		}
	}
}

func TestInvalidFallbackSelectionRemovesEarlierPermission(t *testing.T) {
	target := netip.MustParseAddrPort("127.0.0.1:30001")
	policy, err := NewPolicy([]Origin{{Tag: "native", Fallback: []netip.AddrPort{target}}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := Fallback(EndHandshake(bindPublic(t, policy, "native")), "native", target)
	out, err := NewOutbound(WithPolicy(context.Background(), policy), nil, nil, "private", Options{Target: target})
	if err != nil {
		t.Fatal(err)
	}
	ctx = Fallback(ctx, "other", target)
	if _, err := out.DialContext(ctx, "tcp", M.Socksaddr{Addr: target.Addr(), Port: target.Port()}); !errors.Is(err, ErrScope) {
		t.Fatal("an invalid fallback kept an earlier destination permission", err)
	}
}

func TestHeaderWriteHonorsHandshakeDeadline(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	started := time.Now()
	err := writeHeader(ctx, left, testEndpoints(false))
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() || time.Since(started) > time.Second {
		t.Fatal("private header write ignored the handshake deadline", err)
	}
}
