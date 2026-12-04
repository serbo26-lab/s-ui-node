package connectionpolicy

import (
	"context"
	"net"
	"net/netip"

	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

func BindIngress(ctx context.Context, tag string, conn net.Conn, metadata *adapter.InboundContext) (context.Context, net.Conn, error) {
	ctx, conn, err := ingressproxy.Bind(ctx, tag, conn)
	if err != nil {
		return ctx, conn, err
	}
	if source, exists := ingressproxy.SourceFor(ctx, tag); exists {
		metadata.Source = M.Socksaddr{Addr: source.Addr(), Port: source.Port()}
		ctx = WithSource(ctx, func() netip.Addr { return source.Addr() })
	}
	return ctx, conn, nil
}

func EndIngressHandshake(ctx context.Context) context.Context {
	return ingressproxy.EndHandshake(ctx)
}

func ManagedFallback(ctx context.Context, tag string, destination M.Socksaddr) context.Context {
	return ingressproxy.Fallback(ctx, tag, netip.AddrPortFrom(destination.Addr, destination.Port))
}
