package connectionpolicy

import (
	"context"
	"net/netip"

	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

func AuthenticatedDetour(ctx context.Context, tag string) context.Context {
	return ingressproxy.AuthenticatedDetour(ctx, tag)
}

func BindInjectedIngress(ctx context.Context, tag string, metadata *adapter.InboundContext) (context.Context, bool, error) {
	ctx, injected, err := ingressproxy.BindInjected(ctx, tag)
	if err != nil || !injected {
		return ctx, injected, err
	}
	source, valid := ingressproxy.SourceFor(ctx, tag)
	if !valid || metadata == nil {
		return ctx, false, ingressproxy.ErrScope
	}
	metadata.Source = M.Socksaddr{Addr: source.Addr(), Port: source.Port()}
	return WithSource(ctx, func() netip.Addr { return source.Addr() }), true, nil
}
