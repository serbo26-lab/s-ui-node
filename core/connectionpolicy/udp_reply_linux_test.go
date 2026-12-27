//go:build with_quic

package connectionpolicy_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/alireza0/s-ui/antiabuse/engine"
	ipruntime "github.com/alireza0/s-ui/antiabuse/runtime"
	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/core/connectionpolicy"
	M "github.com/sagernet/sing/common/metadata"
)

// A connected UDP client discards replies from the primary IP when it dialed
// the secondary IP. Keep the first session running across both address changes.
func TestQUICRepliesFollowLocalAddress(t *testing.T) {
	for _, tc := range []struct{ protocol, codec, listen string }{
		{"hysteria2", "gecko", "::"},
		{"hysteria2", "gecko", "0.0.0.0"},
		{"hysteria2", "salamander", "::"},
		{"hysteria", "xplus", "::"},
		{"hysteria2", "plain", "::"},
		{"tuic", "plain", "::"},
	} {
		t.Run(tc.protocol+"/"+tc.codec+"/"+tc.listen, func(t *testing.T) {
			server, client := nativeProxyOptions(t, tc.protocol)
			server["listen"] = tc.listen
			switch tc.codec {
			case "xplus":
				server["obfs"], client["obfs"] = "test-only", "test-only"
			case "gecko", "salamander":
				obfs := map[string]any{"type": tc.codec, "password": "test-only"}
				server["obfs"], client["obfs"] = obfs, obfs
			}
			testAddressRotation(t, server, client)
		})
	}
}

func testAddressRotation(t *testing.T, server, client map[string]any) {
	t.Helper()
	runtime, err := ipruntime.New(engine.DefaultProfile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime.SetUsers(map[ipruntime.Identity]string{{Inbound: "access", User: "user"}: "client"})
	runtime.SetEnabled(true)
	instance := core.NewCoreWithContext(connectionpolicy.WithGuard(context.Background(), runtime))
	runCore(t, instance, []any{server}, []any{map[string]any{"type": "direct", "tag": "direct"}})
	echo, _ := echoServer(t)
	var first net.Conn
	for _, ip := range []string{"127.0.0.1", "127.0.0.2", "127.0.0.1"} {
		client["server"] = ip
		c := core.NewCore()
		runCore(t, c, nil, []any{client})
		out, ok := c.GetInstance().Outbound().Outbound("access")
		if !ok {
			t.Fatal("missing test client")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		t.Cleanup(cancel)
		conn, err := out.DialContext(ctx, "tcp", M.ParseSocksaddr(echo))
		if err != nil {
			t.Fatalf("dial %s: %v", ip, err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		exchange(t, conn)
		assertReportedSource(t, runtime, "127.0.0.1")
		if first == nil {
			first = conn
		}
	}
	exchange(t, first)
}
