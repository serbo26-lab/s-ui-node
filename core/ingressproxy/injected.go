package ingressproxy

import (
	"context"
	"sync/atomic"
)

type injectionKey struct{}

type detourTicket struct {
	policy      *Policy
	source, tag string
	endpoints   Endpoints
	used        atomic.Bool
}

// AuthenticatedDetour seals the only permitted injection for this connection.
// Native adapters call it after authentication and after ending handshake egress.
func AuthenticatedDetour(ctx context.Context, tag string) context.Context {
	ctx = context.WithValue(ctx, injectionKey{}, (*detourTicket)(nil))
	value, valid := authenticatedScope(ctx, tag)
	if !valid {
		return ctx
	}
	target := value.policy.origins[tag].detour
	if target == "" || target == tag {
		return ctx
	}
	if _, exists := value.policy.origins[target]; !exists {
		return ctx
	}
	ticket := &detourTicket{policy: value.policy, source: tag, tag: target, endpoints: value.endpoints}
	return context.WithValue(ctx, injectionKey{}, ticket)
}

func authenticatedScope(ctx context.Context, tag string) (scope, bool) {
	value, exists := ctx.Value(endpointKey{}).(scope)
	valid := exists && value.policy != nil && value.policy == policyFrom(ctx) && value.tag == tag &&
		value.endpoints.valid() && !value.handshake && len(value.targets) == 0
	return value, valid
}

// BindInjected restores a planned authenticated detour without reading a second
// PROXY header from the already authenticated application stream.
func BindInjected(ctx context.Context, tag string) (context.Context, bool, error) {
	ticket, _ := ctx.Value(injectionKey{}).(*detourTicket)
	if ticket == nil {
		return ctx, false, nil
	}
	ctx = context.WithValue(ctx, injectionKey{}, (*detourTicket)(nil))
	value, valid := authenticatedScope(ctx, ticket.source)
	if !valid || ticket.policy != value.policy || ticket.tag != tag || ticket.endpoints != value.endpoints ||
		value.policy.origins[ticket.source].detour != tag || !ticket.used.CompareAndSwap(false, true) {
		return ctx, false, ErrScope
	}
	rule, exists := value.policy.origins[tag]
	if !exists {
		return ctx, false, ErrScope
	}
	value = scope{policy: ticket.policy, tag: tag, endpoints: ticket.endpoints, targets: rule.handshake, handshake: true}
	return context.WithValue(ctx, endpointKey{}, value), true, nil
}

// BindAuthenticatedSource restores a source already verified by a native TLS
// listener's private transport provider. It grants no private handshake egress.
func BindAuthenticatedSource(ctx context.Context, tag string, endpoints Endpoints) (context.Context, error) {
	p := policyFrom(ctx)
	if p == nil || !HasOrigin(ctx, tag) || !endpoints.valid() {
		return ctx, ErrScope
	}
	value := scope{policy: p, tag: tag, endpoints: endpoints}
	ctx = context.WithValue(ctx, injectionKey{}, (*detourTicket)(nil))
	return context.WithValue(ctx, endpointKey{}, value), nil
}
