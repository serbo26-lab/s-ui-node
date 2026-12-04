package connectionpolicy

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/alireza0/s-ui/core/ingressproxy"
	"github.com/sagernet/sing-box/common/tls"
)

func TestRuntimeCancellationInterruptsNativeHandshakeSocketIO(t *testing.T) {
	policy, err := ingressproxy.NewPolicy([]ingressproxy.Origin{{Tag: "native"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(ingressproxy.WithPolicy(t.Context(), policy))
	defer cancel()
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	ctx, conn, err := ingressproxy.Bind(ctx, "native", &physicalIngressConn{Conn: left,
		source: netip.MustParseAddrPort("192.0.2.77:12345"), destination: netip.MustParseAddrPort("192.0.2.1:443")})
	if err != nil {
		t.Fatal(err)
	}
	entered, done := make(chan struct{}), make(chan error, 1)
	config := &captureIngressTLS{handshake: func(_ context.Context, conn net.Conn) (tls.Conn, error) {
		close(entered)
		_, err := conn.Read(make([]byte, 1))
		return nil, err
	}}
	go func() { _, err := ServerIngressHandshake(ctx, conn, config); done <- err }()
	<-entered
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled native handshake reported success")
		}
	case <-time.After(time.Second):
		t.Fatal("native fallback I/O prevented runtime shutdown")
	}
}
