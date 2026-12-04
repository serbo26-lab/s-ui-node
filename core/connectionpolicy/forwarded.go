package connectionpolicy

import (
	"context"
	"net"
	"net/netip"
	"slices"

	"github.com/sagernet/sing/service"
)

type forwardedGuard interface {
	ForwardedSource(netip.Addr, []string) netip.Addr
}

type listenerForwardedGuard interface {
	ForwardedSourceAt(netip.Addr, netip.AddrPort, []string) netip.Addr
}

func forwardedContextAt(ctx context.Context, local net.Addr, headers []string) context.Context {
	guard, ok := service.FromContext[Guard](ctx).(listenerForwardedGuard)
	peer := Source(ctx)
	address, valid := local.(*net.TCPAddr)
	if !ok || peer == nil || !valid {
		return forwardedContext(ctx, headers)
	}
	values, listener := slices.Clone(headers), address.AddrPort()
	return WithSource(ctx, func() netip.Addr { return guard.ForwardedSourceAt(peer(), listener, values) })
}

func forwardedContext(ctx context.Context, headers []string) context.Context {
	guard, ok := service.FromContext[Guard](ctx).(forwardedGuard)
	peer := Source(ctx)
	if !ok || peer == nil {
		return ctx
	}
	values := slices.Clone(headers)
	return WithSource(ctx, func() netip.Addr { return guard.ForwardedSource(peer(), values) })
}
