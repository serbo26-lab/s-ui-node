package connectionpolicy

import (
	"context"
	"net"
	"net/netip"
	"testing"

	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

type physicalIngressConn struct {
	net.Conn
	source, destination netip.AddrPort
}

func (c *physicalIngressConn) RemoteAddr() net.Addr { return net.TCPAddrFromAddrPort(c.source) }
func (c *physicalIngressConn) LocalAddr() net.Addr  { return net.TCPAddrFromAddrPort(c.destination) }

func TestIngressSourceUsesPhysicalSocketOnlyForPlannedNativeTag(t *testing.T) {
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "native"}})
	if err != nil {
		t.Fatal(err)
	}
	physical := netip.MustParseAddrPort("192.0.2.77:12345")
	conn := &physicalIngressConn{source: physical, destination: netip.MustParseAddrPort("192.0.2.1:443")}
	metadata := adapter.InboundContext{Source: M.Socksaddr{Addr: netip.MustParseAddr("198.51.100.77"), Port: 23456}}
	ctx, actual, err := BindIngress(ingressproxy.WithPolicy(context.Background(), policy), "native", conn, &metadata)
	if err != nil || actual != conn || metadata.Source.Addr != physical.Addr() || metadata.Source.Port != physical.Port() {
		t.Fatal("routing metadata replaced the verified physical socket", err)
	}
	if source := Source(ctx); source == nil || source() != physical.Addr() {
		t.Fatal("IP-control source was not bound to the physical socket")
	}
	if source := Source(EndIngressHandshake(ctx)); source == nil || source() != physical.Addr() {
		t.Fatal("ending private egress permission lost IP-control source")
	}
	other := adapter.InboundContext{Source: M.Socksaddr{Addr: netip.MustParseAddr("203.0.113.77"), Port: 34567}}
	if _, _, err := BindIngress(ctx, "unmanaged", conn, &other); err != nil || other.Source.Port != 34567 {
		t.Fatal("an unrelated inbound reused private source metadata", err)
	}
}

func TestUnmanagedIngressPreservesExistingMetadata(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	before := M.Socksaddr{Addr: netip.MustParseAddr("192.0.2.77"), Port: 12345}
	metadata := adapter.InboundContext{Source: before}
	ctx, conn, err := BindIngress(context.Background(), "ordinary", left, &metadata)
	if err != nil || conn != left || metadata.Source != before || Source(ctx) != nil {
		t.Fatal("an unmanaged core changed its original source behavior", err)
	}
}
