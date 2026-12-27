package udpsource

import (
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/sagernet/sing-box/common/listener"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"
)

func quicSocket(t *testing.T, bind string, wrapped bool) net.PacketConn {
	t.Helper()
	addr := badoption.Addr(netip.MustParseAddr(bind))
	l := listener.New(listener.Options{
		Context: t.Context(), Logger: log.NewNOPFactory().Logger(),
		Listen: option.ListenOptions{Listen: &addr},
	})
	t.Cleanup(func() { _ = l.Close() })
	conn, err := ListenQUIC(l, wrapped)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestQUICNativeSocket(t *testing.T) {
	for _, conn := range []net.PacketConn{quicSocket(t, "::", false), quicSocket(t, "127.0.0.1", true)} {
		if _, native := conn.(*net.UDPConn); !native {
			t.Fatalf("expected native UDP socket, got %T", conn)
		}
	}
}

func TestQUICReplyPathSurvivesInterleavedDestinations(t *testing.T) {
	server := quicSocket(t, "::", true)
	client := quicSocket(t, "127.0.0.1", false)
	port := server.LocalAddr().(*net.UDPAddr).Port
	targets := []*net.UDPAddr{
		{IP: net.IPv4(127, 0, 0, 2), Port: port},
		{IP: net.IPv4(127, 0, 0, 1), Port: port},
	}
	// An oversized datagram must not stop subsequent reads.
	if _, err := client.WriteTo([]byte{1, 2, 3}, targets[0]); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	var peers []net.Addr
	for i, target := range targets {
		if _, err := client.WriteTo([]byte{byte(i)}, target); err != nil {
			t.Fatal(err)
		}
		n, from, err := server.ReadFrom(b[:])
		if err != nil || n != 1 || b[0] != byte(i) || from.String() != client.LocalAddr().String() {
			t.Fatalf("read request %d: %v from %v, %v", i, b, from, err)
		}
		peers = append(peers, from)
	}
	// Each saved address must retain its own path, even for the same client port.
	for _, i := range []int{1, 0, 1, 0} {
		if _, err := server.WriteTo([]byte{byte(i)}, peers[i]); err != nil {
			t.Fatal(err)
		}
		n, from, err := client.ReadFrom(b[:])
		if err != nil || n != 1 || b[0] != byte(i) || from.String() != targets[i].String() {
			t.Fatalf("reply %d: %v from %v, want %v, %v", i, b, from, targets[i], err)
		}
	}
}
