package ingressproxy

import (
	"context"
	"net"
	"sync"
)

// Native REALITY fallback copies can outlive DialContext. Closing their exact
// planned socket on cancellation lets a retired runtime finish shutting down.
func connectionLifetime(ctx context.Context, conn net.Conn) net.Conn {
	return &lifetimeConn{Conn: conn, stop: context.AfterFunc(ctx, func() { _ = conn.Close() })}
}

type lifetimeConn struct {
	net.Conn
	stop func() bool
	once sync.Once
}

func (c *lifetimeConn) Close() error {
	c.once.Do(func() { c.stop() })
	return c.Conn.Close()
}

func (c *lifetimeConn) Upstream() any { return c.Conn }
