package ingressproxy

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/sagernet/sing/common/auth"
)

func injectedFixture(t *testing.T) (context.Context, *Policy, netip.AddrPort) {
	t.Helper()
	target := netip.MustParseAddrPort("127.0.0.1:31002")
	policy, err := NewPolicy([]Origin{{Tag: "outer", Detour: "inner"}, {Tag: "inner", Ingress: netip.MustParseAddrPort("127.0.0.1:31001"), Handshake: []netip.AddrPort{target}}, {Tag: "other"}})
	if err != nil {
		t.Fatal(err)
	}
	endpoints := testEndpoints(false)
	conn := &addressedConn{source: endpoints.Source, destination: endpoints.Destination}
	ctx, _, err := Bind(WithPolicy(context.Background(), policy), "outer", conn)
	if err != nil {
		t.Fatal(err)
	}
	return EndHandshake(ctx), policy, target
}

func TestAuthenticatedInjectionPreservesEndpointsAndUsesOnlyTargetHandshake(t *testing.T) {
	ctx, _, target := injectedFixture(t)
	ticket := AuthenticatedDetour(ctx, "outer")
	actual, bound, err := BindInjected(ticket, "inner")
	if err != nil || !bound {
		t.Fatalf("planned authenticated injection was rejected: %v", err)
	}
	value := actual.Value(endpointKey{}).(scope)
	if value.tag != "inner" || value.endpoints != testEndpoints(false) || !value.handshake || len(value.targets) != 1 || !value.targets[target] {
		t.Fatalf("injected scope escaped the target's plan: %+v", value)
	}
	if source, valid := SourceFor(actual, "inner"); !valid || source != testEndpoints(false).Source {
		t.Fatal("injected private listener lost the original client source")
	}
	ended := EndHandshake(actual).Value(endpointKey{}).(scope)
	if ended.handshake || len(ended.targets) != 0 || ended.endpoints != value.endpoints {
		t.Fatal("authenticated application retained private handshake permission")
	}
	if _, _, err := BindInjected(ticket, "inner"); !errors.Is(err, ErrScope) {
		t.Fatalf("one authenticated ticket was consumed twice: %v", err)
	}
	if _, bound, err := BindInjected(actual, "inner"); err != nil || bound {
		t.Fatal("consumed context kept a reusable injection ticket", err)
	}
}

func TestInjectionRejectsWrongPolicyTagAndChangedSourceScope(t *testing.T) {
	for _, mutation := range []string{"policy", "tag", "source", "source-tag", "handshake", "egress"} {
		t.Run(mutation, func(t *testing.T) {
			ctx, policy, target := injectedFixture(t)
			ctx = AuthenticatedDetour(ctx, "outer")
			tag := "inner"
			value := ctx.Value(endpointKey{}).(scope)
			switch mutation {
			case "policy":
				other, err := NewPolicy([]Origin{{Tag: "outer", Detour: "inner"}, {Tag: "inner"}})
				if err != nil {
					t.Fatal(err)
				}
				ctx = WithPolicy(ctx, other)
			case "tag":
				tag = "other"
			case "source":
				value.endpoints.Source = netip.MustParseAddrPort("192.0.2.99:45678")
				ctx = context.WithValue(ctx, endpointKey{}, value)
			case "source-tag":
				value.tag = "other"
				ctx = context.WithValue(ctx, endpointKey{}, value)
			case "handshake":
				value.handshake = true
				ctx = context.WithValue(ctx, endpointKey{}, value)
			case "egress":
				value.targets = map[netip.AddrPort]bool{target: true}
				ctx = context.WithValue(ctx, endpointKey{}, value)
			}
			_ = policy
			if _, bound, err := BindInjected(ctx, tag); bound || !errors.Is(err, ErrScope) {
				t.Fatalf("unplanned injection %s was accepted: %v", mutation, err)
			}
		})
	}
}

func TestOnlyBoundAuthenticatedAdapterCanSealDetour(t *testing.T) {
	ctx, policy, _ := injectedFixture(t)
	contexts := []context.Context{context.Background(), WithPolicy(context.Background(), policy), auth.ContextWithUser(context.Background(), "client/1")}
	value := ctx.Value(endpointKey{}).(scope)
	value.handshake = true
	contexts = append(contexts, context.WithValue(ctx, endpointKey{}, value))
	for _, current := range contexts {
		if _, bound, err := BindInjected(AuthenticatedDetour(current, "outer"), "inner"); err != nil || bound {
			t.Fatal("routing/user metadata alone minted a private injection ticket", err)
		}
	}
	if _, bound, err := BindInjected(AuthenticatedDetour(ctx, "other"), "inner"); err != nil || bound {
		t.Fatal("an unrelated adapter minted the bound origin's ticket", err)
	}
}

func TestUnmanagedInnerDoesNotAcquireInjectionPermission(t *testing.T) {
	policy, err := NewPolicy([]Origin{{Tag: "outer", Detour: "ordinary"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := BindAuthenticatedSource(WithPolicy(context.Background(), policy), "outer", testEndpoints(false))
	if err != nil {
		t.Fatal(err)
	}
	ctx = AuthenticatedDetour(ctx, "outer")
	if _, bound, err := BindInjected(ctx, "ordinary"); err != nil || bound {
		t.Fatal("plain inner protocol acquired private-listener privileges", err)
	}
	if source, valid := SourceFor(ctx, "outer"); !valid || source != testEndpoints(false).Source {
		t.Fatal("plain paired protocol lost its existing verified source")
	}
}

func TestTransportSourceScopeHasNoEgressAndCanSealOnlyItsPlannedDetour(t *testing.T) {
	_, policy, _ := injectedFixture(t)
	ctx, err := BindAuthenticatedSource(WithPolicy(context.Background(), policy), "outer", testEndpoints(false))
	if err != nil {
		t.Fatal(err)
	}
	value := ctx.Value(endpointKey{}).(scope)
	if value.handshake || len(value.targets) != 0 {
		t.Fatal("restoring an authenticated transport source granted private egress")
	}
	if _, bound, err := BindInjected(AuthenticatedDetour(ctx, "outer"), "inner"); err != nil || !bound {
		t.Fatal("verified web transport could not enter its planned native detour", err)
	}
	for _, invalid := range []struct {
		ctx       context.Context
		tag       string
		endpoints Endpoints
	}{{context.Background(), "outer", testEndpoints(false)}, {WithPolicy(context.Background(), policy), "unknown", testEndpoints(false)}, {WithPolicy(context.Background(), policy), "outer", Endpoints{}}} {
		if _, err := BindAuthenticatedSource(invalid.ctx, invalid.tag, invalid.endpoints); !errors.Is(err, ErrScope) {
			t.Fatal("invalid transport provenance was accepted", err)
		}
	}
}
