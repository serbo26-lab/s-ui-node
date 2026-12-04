package core

import (
	"context"
	"net"
	"net/netip"
	"testing"

	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/adapter"
)

type trackerIngressConn struct{ net.Conn }

func (*trackerIngressConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 443}
}
func (*trackerIngressConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 2), Port: 12345}
}

type trackerIngressOutbound struct {
	adapter.Outbound
	kind string
}

func (o trackerIngressOutbound) Type() string { return o.kind }
func (o trackerIngressOutbound) Tag() string  { return "test-outbound" }

func TestTrackerOmitsOnlyPlannedUnauthenticatedFallbackHop(t *testing.T) {
	target := netip.MustParseAddrPort("127.0.0.1:30001")
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "trojan", Fallback: []netip.AddrPort{target}}})
	if err != nil {
		t.Fatal(err)
	}
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	ctx, conn, err := ingressproxy.Bind(ingressproxy.WithPolicy(t.Context(), policy), "trojan", &trackerIngressConn{left})
	if err != nil {
		t.Fatal(err)
	}
	ctx = ingressproxy.EndHandshake(ctx)
	fallback := ingressproxy.Fallback(ctx, "trojan", target)
	for _, check := range []struct {
		name           string
		ctx            context.Context
		user, outbound string
		tracked        bool
	}{
		{"planned-hop", fallback, "", ingressproxy.OutboundType, false},
		{"authenticated", fallback, "alice", ingressproxy.OutboundType, true},
		{"ordinary", ctx, "", "direct", true},
		{"unplanned-internal", ctx, "", ingressproxy.OutboundType, true},
		{"different-outbound", fallback, "", "direct", true},
	} {
		t.Run(check.name, func(t *testing.T) {
			tracker := NewSessionTracker()
			actual := tracker.RoutedConnection(check.ctx, conn, adapter.InboundContext{Inbound: "trojan", User: check.user}, nil, trackerIngressOutbound{kind: check.outbound})
			if len(tracker.Sessions()) != map[bool]int{false: 0, true: 1}[check.tracked] || (actual != conn) != check.tracked {
				t.Fatal("traffic tracking did not respect authenticated fallback ownership")
			}
		})
	}
}
