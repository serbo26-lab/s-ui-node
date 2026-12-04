package ingressproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"
)

type addressedConn struct {
	net.Conn
	source, destination netip.AddrPort
}

func (c *addressedConn) RemoteAddr() net.Addr { return net.TCPAddrFromAddrPort(c.source) }
func (c *addressedConn) LocalAddr() net.Addr  { return net.TCPAddrFromAddrPort(c.destination) }

func TestPrivateIngressRequiresExactListenerAndPeer(t *testing.T) {
	target := netip.MustParseAddrPort("127.0.0.1:30001")
	policy, err := NewPolicy([]Origin{{Tag: "private-trojan", Ingress: target}})
	if err != nil {
		t.Fatal(err)
	}
	for _, valid := range []bool{true, false} {
		testPrivateIngress(t, policy, target, valid)
	}
}

func testPrivateIngress(t *testing.T, policy *Policy, target netip.AddrPort, valid bool) {
	t.Helper()
	left, right := net.Pipe()
	defer left.Close()
	conn := &addressedConn{left, netip.MustParseAddrPort("127.0.0.1:32000"), target}
	if !valid {
		conn.destination = netip.MustParseAddrPort("127.0.0.1:30002")
	}
	done := make(chan error, 1)
	go func() {
		defer right.Close()
		if err := Write(right, testEndpoints(false)); err != nil {
			done <- err
			return
		}
		_, err := io.WriteString(right, "TLS")
		done <- err
	}()
	ctx, actual, err := Bind(WithPolicy(context.Background(), policy), "private-trojan", conn)
	if valid {
		if err != nil {
			t.Fatal(err)
		}
		if source, exists := Source(ctx); !exists || source != testEndpoints(false).Source {
			t.Fatal("verified source was lost")
		}
		if address(actual.RemoteAddr()) != testEndpoints(false).Source {
			t.Fatal("native socket source was not restored")
		}
		body, err := io.ReadAll(actual)
		if err != nil || string(body) != "TLS" {
			t.Fatal("application bytes consumed", err)
		}
	} else if err == nil {
		t.Fatal("an unrelated loopback listener was trusted")
	}
	left.Close()
	<-done
}

func TestPublicAndUnmanagedListenersNeverTrustProxyBytes(t *testing.T) {
	policy, err := NewPolicy([]Origin{{Tag: "public-reality", Handshake: []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:30001")}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, managed := range []bool{false, true} {
		left, right := net.Pipe()
		conn := &addressedConn{left, testEndpoints(false).Source, testEndpoints(false).Destination}
		ctx := context.Background()
		if managed {
			ctx = WithPolicy(ctx, policy)
		}
		ctx, actual, err := Bind(ctx, "public-reality", conn)
		if err != nil || actual != conn {
			t.Fatal("public connection was changed", err)
		}
		if source, exists := Source(ctx); exists != managed || managed && source != conn.source {
			t.Fatal("unmanaged behavior or physical source changed")
		}
		left.Close()
		right.Close()
	}
}

func TestPrivateIngressRejectsNonlocalPeerWithoutReading(t *testing.T) {
	target := netip.MustParseAddrPort("127.0.0.1:30001")
	policy, err := NewPolicy([]Origin{{Tag: "private-trojan", Ingress: target}})
	if err != nil {
		t.Fatal(err)
	}
	conn := &addressedConn{source: testEndpoints(false).Source, destination: target}
	if _, _, err := Bind(WithPolicy(context.Background(), policy), "private-trojan", conn); !errors.Is(err, ErrScope) {
		t.Fatal("an external physical peer gained private header trust", err)
	}
}

func TestPrivateHeaderReadHonorsHandshakeDeadline(t *testing.T) {
	target := netip.MustParseAddrPort("127.0.0.1:30001")
	policy, err := NewPolicy([]Origin{{Tag: "private-trojan", Ingress: target}})
	if err != nil {
		t.Fatal(err)
	}
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	conn := &addressedConn{left, netip.MustParseAddrPort("127.0.0.1:32000"), target}
	ctx, cancel := context.WithTimeout(WithPolicy(context.Background(), policy), 10*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, _, err = Bind(ctx, "private-trojan", conn)
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() || time.Since(started) > time.Second {
		t.Fatal("header read ignored the handshake deadline", err)
	}
}

func TestPolicyRejectsInvalidOrExternalEndpoints(t *testing.T) {
	tests := []Origin{
		{},
		{Tag: "private", Ingress: netip.AddrPortFrom(netip.Addr{}, 30001)},
		{Tag: "private", Ingress: netip.MustParseAddrPort("192.0.2.77:443")},
		{Tag: "private", Handshake: []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:0")}},
		{Tag: "private", Fallback: []netip.AddrPort{netip.MustParseAddrPort("192.0.2.77:443")}},
	}
	for _, origin := range tests {
		if _, err := NewPolicy([]Origin{origin}); !errors.Is(err, ErrScope) {
			t.Fatal("an invalid runtime origin was accepted", origin, err)
		}
	}
	if _, err := NewPolicy([]Origin{{Tag: "same"}, {Tag: "same"}}); !errors.Is(err, ErrScope) {
		t.Fatal("duplicate native origins were accepted", err)
	}
}

func TestInvalidPhysicalAddressesFailClosed(t *testing.T) {
	policy, err := NewPolicy([]Origin{{Tag: "public"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithPolicy(context.Background(), policy)
	if _, _, err := Bind(ctx, "public", nil); !errors.Is(err, ErrScope) {
		t.Fatal("missing connection was accepted", err)
	}
	conn := &addressedConn{destination: testEndpoints(false).Destination}
	if _, _, err := Bind(ctx, "public", conn); !errors.Is(err, ErrScope) {
		t.Fatal("missing physical source was accepted", err)
	}
	var absent *net.TCPAddr
	for _, value := range []net.Addr{nil, absent, &net.TCPAddr{}, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: -1}} {
		if address(value).IsValid() {
			t.Fatal("invalid physical socket endpoint was accepted", value)
		}
	}
}

func TestSourceIsBoundToCurrentPolicyAndOrigin(t *testing.T) {
	policy, err := NewPolicy([]Origin{{Tag: "native"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := bindPublic(t, policy, "native")
	if _, exists := SourceFor(ctx, "other"); exists {
		t.Fatal("an unrelated inbound reused the source binding")
	}
	if _, exists := SourceFor(ctx, "native"); !exists {
		t.Fatal("the native source binding was lost")
	}
	other, err := NewPolicy([]Origin{{Tag: "native"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := Source(WithPolicy(ctx, other)); exists {
		t.Fatal("a replaced runtime policy reused an old source binding")
	}
}

func TestPublicListenerDoesNotConsumeClientProxyHeader(t *testing.T) {
	policy, err := NewPolicy([]Origin{{Tag: "public"}})
	if err != nil {
		t.Fatal(err)
	}
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	if err := left.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := right.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	physical := testEndpoints(false)
	conn := &addressedConn{left, physical.Source, physical.Destination}
	var forged bytes.Buffer
	spoof := physical
	spoof.Source = netip.MustParseAddrPort("198.51.100.77:12345")
	if err := Write(&forged, spoof); err != nil {
		t.Fatal(err)
	}
	body := append([]byte(nil), forged.Bytes()...)
	done := make(chan error, 1)
	go func() {
		_, err := right.Write(body)
		done <- err
	}()
	ctx, actual, err := Bind(WithPolicy(context.Background(), policy), "public", conn)
	if err != nil {
		t.Fatal(err)
	}
	received := make([]byte, len(body))
	if _, err := io.ReadFull(actual, received); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if source, exists := Source(ctx); !exists || source != physical.Source || !bytes.Equal(received, body) {
		t.Fatal("public traffic gained PROXY trust or its payload was consumed")
	}
}
