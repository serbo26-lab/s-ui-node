package core

import (
	"context"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/httpclient"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common"
	"github.com/sagernet/sing/service"
)

// routingHTTP is the HTTP client manager a routing generation has, for its
// rule-sets. It makes clients of its own and does not use those of the box, for
// two reasons. The manager of the box keeps every client until the box closes,
// and with a client that a rule-set describes on the spot, the whole
// generation. And it only knows the clients the box was started with, while the
// first remote rule-set brings the default client with it.
type routingHTTP struct {
	*httpclient.Manager
	boxRegistry service.Registry
}

var (
	_ adapter.HTTPClientManager = (*routingHTTP)(nil)
	_ adapter.Referrer          = (*routingHTTP)(nil)
)

func newRoutingHTTP(ctx context.Context, boxRegistry service.Registry, logger log.ContextLogger, options option.Options) *routingHTTP {
	return &routingHTTP{
		Manager:     httpclient.NewManager(ctx, logger, options.HTTPClients, common.PtrValueOrDefault(options.Route).DefaultHTTPClient),
		boxRegistry: boxRegistry,
	}
}

func (m *routingHTTP) box() adapter.HTTPClientManager {
	// Resolve the current manager in the box registry, never in the
	// generation registry where the client manager is this wrapper.
	manager, _ := m.boxRegistry.Get(common.DefaultValue[*adapter.HTTPClientManager]()).(adapter.HTTPClientManager)
	return manager
}

// DefaultTransport is the default client of the config, or the one the box
// falls back to when there is none.
func (m *routingHTTP) DefaultTransport() adapter.HTTPTransport {
	if transport := m.Manager.DefaultTransport(); transport != nil {
		return transport
	}
	return m.box().DefaultTransport()
}

// References names what the clients of the box and of the generation dial
// through.
func (m *routingHTTP) References() ([]string, []string) {
	outbounds, servers := m.Manager.References()
	if box, isReferrer := m.box().(adapter.Referrer); isReferrer {
		boxOutbounds, boxServers := box.References()
		outbounds, servers = append(outbounds, boxOutbounds...), append(servers, boxServers...)
	}
	return outbounds, servers
}
