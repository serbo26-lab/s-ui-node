package connectionpolicy

import (
	"context"
	"net"

	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/common/tls"
)

// ServerIngressHandshake keeps native TLS, but also interrupts the socket when
// a managed fallback copy ignores context cancellation inside its own I/O loop.
func ServerIngressHandshake(ctx context.Context, conn net.Conn, config tls.ServerConfig) (tls.Conn, error) {
	if _, managed := ingressproxy.Source(ctx); !managed {
		return tls.ServerHandshake(ctx, conn, config)
	}
	if timeout := config.HandshakeTimeout(); timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	return tls.ServerHandshake(ctx, conn, config)
}
