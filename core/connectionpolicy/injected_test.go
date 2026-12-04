package connectionpolicy

import (
	"context"
	"net/netip"
	"testing"

	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

func TestAuthenticatedInjectionRestoresVerifiedSourceInsteadOfRoutingMetadata(t *testing.T) {
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "outer", Detour: "inner"}, {Tag: "inner", Ingress: netip.MustParseAddrPort("127.0.0.1:31001")}})
	if err != nil {
		t.Fatal(err)
	}
	physical := netip.MustParseAddrPort("192.0.2.77:12345")
	ctx, err := ingressproxy.BindAuthenticatedSource(ingressproxy.WithPolicy(context.Background(), policy), "outer", ingressproxy.Endpoints{Source: physical, Destination: netip.MustParseAddrPort("192.0.2.1:443")})
	if err != nil {
		t.Fatal(err)
	}
	metadata := adapter.InboundContext{Source: M.Socksaddr{Addr: netip.MustParseAddr("198.51.100.77"), Port: 54321}, LastInbound: "forged"}
	ctx, injected, err := BindInjectedIngress(AuthenticatedDetour(ctx, "outer"), "inner", &metadata)
	if err != nil || !injected || metadata.Source.Addr != physical.Addr() || metadata.Source.Port != physical.Port() {
		t.Fatal("routing metadata replaced the sealed physical source", err)
	}
	if provider := Source(ctx); provider == nil || provider() != physical.Addr() {
		t.Fatal("IP-control provider was not restored for authenticated injection")
	}
}

func TestRoutingMetadataDoesNotAuthorizePrivateInjection(t *testing.T) {
	metadata := adapter.InboundContext{Source: M.Socksaddr{Addr: netip.MustParseAddr("192.0.2.77"), Port: 12345}, LastInbound: "outer"}
	if _, injected, err := BindInjectedIngress(context.Background(), "inner", &metadata); err != nil || injected {
		t.Fatal("untrusted metadata authorized injection", err)
	}
}
