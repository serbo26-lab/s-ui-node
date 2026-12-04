package connectionpolicy

import (
	"context"
	"net"
	"net/netip"

	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/tls"
	M "github.com/sagernet/sing/common/metadata"
)

// ManagedIngressTLS binds a planned socket before native TLS transports use a
// background handshake context. Unmanaged listeners retain their original config.
func ManagedIngressTLS(ctx context.Context, tag string, config tls.ServerConfig) tls.ServerConfig {
	if config == nil || !ingressproxy.HasOrigin(ctx, tag) {
		return config
	}
	return &managedIngressTLS{ServerConfig: config, handshake: managedHandshake(ctx, tag), tag: tag}
}

type managedIngressTLS struct {
	tls.ServerConfig
	handshake func(context.Context, net.Conn, tls.ServerConfig) (tls.Conn, error)
	tag       string
}

var _ tls.ServerConfigCompat = (*managedIngressTLS)(nil)

func managedHandshake(base context.Context, tag string) func(context.Context, net.Conn, tls.ServerConfig) (tls.Conn, error) {
	return func(ctx context.Context, conn net.Conn, config tls.ServerConfig) (tls.Conn, error) {
		if err := base.Err(); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithCancel(ingressproxy.InheritPolicy(ctx, base))
		stop := context.AfterFunc(base, cancel)
		defer stop()
		defer cancel()
		var metadata adapter.InboundContext
		bound, actual, err := BindIngress(ctx, tag, conn, &metadata)
		if err != nil {
			return nil, err
		}
		return ServerIngressHandshake(bound, actual, config)
	}
}

func (c *managedIngressTLS) ServerHandshake(ctx context.Context, conn net.Conn) (tls.Conn, error) {
	return c.handshake(ctx, conn, c.ServerConfig)
}

func (c *managedIngressTLS) Server(conn net.Conn) (tls.Conn, error) {
	return c.ServerHandshake(context.Background(), conn)
}

func (c *managedIngressTLS) Clone() tls.Config {
	clone := c.ServerConfig.Clone()
	if server, ok := clone.(tls.ServerConfig); ok {
		return &managedIngressTLS{ServerConfig: server, handshake: c.handshake, tag: c.tag}
	}
	return clone
}

func managedTLSTag(config tls.ServerConfig) string {
	if managed, ok := config.(*managedIngressTLS); ok {
		return managed.tag
	}
	return ""
}

type transportIngressKey struct{}
type transportIngressSource struct {
	tag string
	get func() ingressproxy.Endpoints
}

func withTransportIngress(ctx context.Context, tag string, source func() ingressproxy.Endpoints) context.Context {
	if tag == "" {
		return ctx
	}
	return context.WithValue(ctx, transportIngressKey{}, transportIngressSource{tag, source})
}

func transportIngressRestorer(ctx context.Context) func(context.Context) context.Context {
	source, exists := ctx.Value(transportIngressKey{}).(transportIngressSource)
	if !exists {
		return nil
	}
	return func(target context.Context) context.Context {
		target = ingressproxy.InheritPolicy(target, ctx)
		return context.WithValue(target, transportIngressKey{}, source)
	}
}

func transportEndpoints(remote, local net.Addr) ingressproxy.Endpoints {
	source, destination := M.SocksaddrFromNet(remote), M.SocksaddrFromNet(local)
	return ingressproxy.Endpoints{
		Source:      netip.AddrPortFrom(source.Addr.Unmap(), source.Port),
		Destination: netip.AddrPortFrom(destination.Addr.Unmap(), destination.Port),
	}
}

// BindTransportIngress restores the socket after HTTP routing headers or gRPC
// metadata are parsed. Handshake forwarding permissions never enter this context.
func BindTransportIngress(ctx context.Context, tag string, metadata *adapter.InboundContext) (context.Context, error) {
	if !ingressproxy.HasOrigin(ctx, tag) {
		return ctx, nil
	}
	if metadata == nil {
		return ctx, ingressproxy.ErrScope
	}
	source, exists := ctx.Value(transportIngressKey{}).(transportIngressSource)
	if !exists || source.tag != tag || source.get == nil {
		return ctx, ingressproxy.ErrScope
	}
	endpoints := source.get()
	ctx, err := ingressproxy.BindAuthenticatedSource(ctx, tag, endpoints)
	if err != nil {
		return ctx, err
	}
	address := endpoints.Source
	metadata.Source = M.Socksaddr{Addr: address.Addr().Unmap(), Port: address.Port()}
	return WithSource(EndIngressHandshake(ctx), func() netip.Addr { return address.Addr().Unmap() }), nil
}
