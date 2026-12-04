package ingressproxy

import (
	"context"
	"net"
	"net/netip"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

const OutboundType = "internal_node_proxy"

type Options struct {
	Target netip.AddrPort `json:"target"`
}

func Register(registry *outbound.Registry) {
	outbound.Register[Options](registry, OutboundType, NewOutbound)
}

type Outbound struct {
	outbound.Adapter
	policy *Policy
	target netip.AddrPort
}

func NewOutbound(ctx context.Context, _ adapter.Router, _ log.ContextLogger, tag string, options Options) (adapter.Outbound, error) {
	p := policyFrom(ctx)
	if p == nil || !p.permitsTarget(options.Target) {
		return nil, ErrScope
	}
	return &Outbound{Adapter: outbound.NewAdapter(OutboundType, tag, []string{N.NetworkTCP}, nil), policy: p, target: options.Target}, nil
}

func (p *Policy) permitsTarget(target netip.AddrPort) bool {
	if !privateTarget(target) {
		return false
	}
	for _, value := range p.origins {
		if value.handshake[target] || value.fallback[target] {
			return true
		}
	}
	return false
}

func (o *Outbound) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	value, exists := ctx.Value(endpointKey{}).(scope)
	if network != N.NetworkTCP || !exists || value.policy != o.policy || policyFrom(ctx) != o.policy || !value.targets[o.target] || !destination.Addr.IsValid() || destination.Fqdn != "" {
		return nil, ErrScope
	}
	actual := netip.AddrPortFrom(destination.Addr.Unmap(), destination.Port)
	if actual != o.target {
		return nil, ErrScope
	}
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, o.target.String())
	if err != nil {
		return nil, err
	}
	if err := writeHeader(ctx, conn, value.endpoints); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return connectionLifetime(ctx, conn), nil
}

func writeHeader(ctx context.Context, conn net.Conn, endpoints Endpoints) error {
	deadline := time.Now().Add(3 * time.Second)
	if limit, exists := ctx.Deadline(); exists && limit.Before(deadline) {
		deadline = limit
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	defer func() { _ = conn.SetWriteDeadline(time.Time{}) }()
	return Write(conn, endpoints)
}

func (o *Outbound) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, ErrScope
}
