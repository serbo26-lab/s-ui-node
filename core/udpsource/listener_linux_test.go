package udpsource

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/sagernet/sing-box/common/listener"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/json/badoption"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"golang.org/x/sys/unix"
)

func TestOneSocketRepliesFromEachLocalDestination(t *testing.T) {
	for _, bind := range []string{"0.0.0.0", "::"} {
		t.Run(bind, func(t *testing.T) {
			address := badoption.Addr(netip.MustParseAddr(bind))
			l := New(listener.Options{Context: context.Background(), Logger: log.NewNOPFactory().Logger(),
				Network: []string{N.NetworkUDP}, Listen: option.ListenOptions{Listen: &address}},
				func(buffer *buf.Buffer, source M.Socksaddr, writer N.PacketWriter) {
					if err := writer.WritePacket(buffer, source); err != nil {
						t.Errorf("reply: %v", err)
					}
				})
			if err := l.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = l.Close() })
			port := l.udp.LocalAddr().(*net.UDPAddr).Port
			client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(3 * time.Second))
			// Reuse a single source port while alternating the local destination.
			for _, last := range []byte{1, 2, 1, 2} {
				target := netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, last}), uint16(port))
				if _, err := client.WriteToUDPAddrPort([]byte{last}, target); err != nil {
					t.Fatal(err)
				}
				var payload [8]byte
				n, from, err := client.ReadFromUDPAddrPort(payload[:])
				if err != nil {
					t.Fatal(err)
				}
				if from != target || n != 1 || payload[0] != last {
					t.Fatalf("reply %v %v, want source %v", from, payload[:n], target)
				}
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMissingAndTruncatedDestinationNeverFallBackToDefaultSource(t *testing.T) {
	for _, flags := range []int{0, unix.MSG_CTRUNC, unix.MSG_TRUNC} {
		if _, err := replyControl(nil, flags); err == nil {
			t.Fatalf("missing/truncated destination accepted: %d", flags)
		}
	}
}
