package ingressproxy

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"
)

var ErrScope = errors.New("managed_proxy_scope_mismatch")

// Origin is installed by the node runtime, never obtained from a client or
// inferred from routing metadata. A zero Ingress denotes a public listener.
type Origin struct {
	Tag       string
	Ingress   netip.AddrPort
	Handshake []netip.AddrPort
	Fallback  []netip.AddrPort
	Detour    string
}

type origin struct {
	ingress   netip.AddrPort
	handshake map[netip.AddrPort]bool
	fallback  map[netip.AddrPort]bool
	detour    string
}

type Policy struct{ origins map[string]origin }
type policyKey struct{}
type endpointKey struct{}

type scope struct {
	policy    *Policy
	tag       string
	endpoints Endpoints
	targets   map[netip.AddrPort]bool
	handshake bool
}

func NewPolicy(origins []Origin) (*Policy, error) {
	p := &Policy{origins: map[string]origin{}}
	for _, value := range origins {
		if value.Tag == "" {
			return nil, ErrScope
		}
		if _, exists := p.origins[value.Tag]; exists {
			return nil, ErrScope
		}
		if value.Ingress != (netip.AddrPort{}) && !privateTarget(value.Ingress) {
			return nil, ErrScope
		}
		a, err := privateTargets(value.Handshake)
		if err != nil {
			return nil, err
		}
		b, err := privateTargets(value.Fallback)
		if err != nil {
			return nil, err
		}
		p.origins[value.Tag] = origin{ingress: value.Ingress, handshake: a, fallback: b, detour: value.Detour}
	}
	return p, nil
}

func privateTarget(value netip.AddrPort) bool {
	return value.Addr() == netip.MustParseAddr("127.0.0.1") && value.Port() != 0
}

func privateTargets(values []netip.AddrPort) (map[netip.AddrPort]bool, error) {
	out := make(map[netip.AddrPort]bool, len(values))
	for _, value := range values {
		if !privateTarget(value) {
			return nil, ErrScope
		}
		out[value] = true
	}
	return out, nil
}

func WithPolicy(ctx context.Context, policy *Policy) context.Context {
	return context.WithValue(ctx, policyKey{}, policy)
}

// InheritPolicy restores only the immutable runtime plan after a native
// transport deliberately duplicates its context. Connection grants are not copied.
func InheritPolicy(ctx, source context.Context) context.Context {
	return WithPolicy(ctx, policyFrom(source))
}

func policyFrom(ctx context.Context) *Policy {
	p, _ := ctx.Value(policyKey{}).(*Policy)
	return p
}

func HasOrigin(ctx context.Context, tag string) bool {
	p := policyFrom(ctx)
	if p == nil {
		return false
	}
	_, exists := p.origins[tag]
	return exists
}

// Bind is called before TLS only by locally managed native protocol adapters.
// Public listeners never interpret a PROXY header supplied by their peer.
func Bind(ctx context.Context, tag string, conn net.Conn) (context.Context, net.Conn, error) {
	p := policyFrom(ctx)
	if p == nil {
		return ctx, conn, nil
	}
	rule, exists := p.origins[tag]
	if !exists {
		return ctx, conn, nil
	}
	if conn == nil {
		return ctx, conn, ErrScope
	}
	endpoints := Endpoints{address(conn.RemoteAddr()), address(conn.LocalAddr())}
	if rule.ingress.IsValid() {
		var err error
		endpoints, err = readPrivate(ctx, conn, rule.ingress)
		if err != nil {
			return ctx, conn, err
		}
		conn = &endpointConn{Conn: conn, endpoints: endpoints}
	}
	if !endpoints.valid() {
		return ctx, conn, ErrScope
	}
	return context.WithValue(ctx, endpointKey{}, scope{policy: p, tag: tag, endpoints: endpoints, targets: rule.handshake, handshake: true}), conn, nil
}

func readPrivate(ctx context.Context, conn net.Conn, expected netip.AddrPort) (Endpoints, error) {
	if address(conn.LocalAddr()) != expected || address(conn.RemoteAddr()).Addr() != netip.MustParseAddr("127.0.0.1") {
		return Endpoints{}, ErrScope
	}
	deadline := time.Now().Add(3 * time.Second)
	if limit, exists := ctx.Deadline(); exists && limit.Before(deadline) {
		deadline = limit
	}
	if err := conn.SetReadDeadline(deadline); err != nil {
		return Endpoints{}, err
	}
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()
	return Read(conn)
}

func EndHandshake(ctx context.Context) context.Context {
	if value, exists := ctx.Value(endpointKey{}).(scope); exists {
		value.targets = nil
		value.handshake = false
		return context.WithValue(ctx, endpointKey{}, value)
	}
	return ctx
}

func Fallback(ctx context.Context, tag string, target netip.AddrPort) context.Context {
	value, exists := ctx.Value(endpointKey{}).(scope)
	if !exists {
		return ctx
	}
	if value.handshake || value.policy == nil || value.tag != tag || !value.policy.origins[tag].fallback[target] {
		value.targets = nil
		return context.WithValue(ctx, endpointKey{}, value)
	}
	value.targets = map[netip.AddrPort]bool{target: true}
	return context.WithValue(ctx, endpointKey{}, value)
}

func Source(ctx context.Context) (netip.AddrPort, bool) {
	value, exists := ctx.Value(endpointKey{}).(scope)
	return value.endpoints.Source, exists && value.policy == policyFrom(ctx) && value.endpoints.valid()
}

func SourceFor(ctx context.Context, tag string) (netip.AddrPort, bool) {
	value, exists := ctx.Value(endpointKey{}).(scope)
	source, valid := Source(ctx)
	return source, exists && valid && value.tag == tag
}

// Forwarding marks only the unauthenticated, planned native fallback hop.
// The authenticated downstream connection owns the user's traffic counters.
func Forwarding(ctx context.Context) bool {
	value, exists := ctx.Value(endpointKey{}).(scope)
	return exists && !value.handshake && value.policy == policyFrom(ctx) && len(value.targets) == 1
}

func address(value net.Addr) netip.AddrPort {
	if tcp, ok := value.(*net.TCPAddr); ok && tcp != nil && tcp.Port > 0 && tcp.Port <= 65535 {
		parsed := tcp.AddrPort()
		if !parsed.IsValid() {
			return netip.AddrPort{}
		}
		return netip.AddrPortFrom(parsed.Addr().Unmap(), parsed.Port())
	}
	return netip.AddrPort{}
}

type endpointConn struct {
	net.Conn
	endpoints Endpoints
}

func (c *endpointConn) RemoteAddr() net.Addr { return net.TCPAddrFromAddrPort(c.endpoints.Source) }
func (c *endpointConn) LocalAddr() net.Addr  { return net.TCPAddrFromAddrPort(c.endpoints.Destination) }
func (c *endpointConn) Upstream() any        { return c.Conn }
