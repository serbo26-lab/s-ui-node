package udpsource

import (
	"net"
	"net/netip"

	"github.com/sagernet/sing-box/common/listener"
)

// ListenQUIC keeps quic-go's native packet-info handling for bare UDP sockets.
// A sing-quic codec hides ReadMsgUDP and WriteMsgUDP, leaving only the peer
// address to carry the reply path through ReadFrom, QUIC and WriteTo.
func ListenQUIC(l *listener.Listener, wrapped bool) (net.PacketConn, error) {
	bind := l.ListenOptions().Listen
	if !sourceAware || !wrapped || bind == nil || !netip.Addr(*bind).Unmap().IsUnspecified() {
		return l.ListenUDP()
	}
	conn, err := l.ListenUDPWithConfig(net.ListenConfig{Control: enableSource})
	if err != nil {
		return nil, err
	}
	return &replyConn{PacketConn: conn, udp: l.UDPConn()}, nil
}

// Keep the original peer's Network and String for authentication, IP limits
// and accounting. The same peer can contact two local IPs concurrently.
type replyAddr struct {
	*net.UDPAddr
	control []byte
}

// Expose only net.PacketConn so a codec cannot bypass WriteTo via the raw fd.
type replyConn struct {
	net.PacketConn
	udp *net.UDPConn
}

func (c *replyConn) ReadFrom(b []byte) (int, net.Addr, error) {
	var oob [256]byte
	for {
		n, size, flags, peer, err := c.udp.ReadMsgUDP(b, oob[:])
		if err != nil {
			return 0, nil, err
		}
		control, err := replyControl(oob[:size], flags)
		if err != nil {
			// A truncated datagram must not take down the shared QUIC listener.
			continue
		}
		return n, &replyAddr{peer, control}, nil
	}
}

func (c *replyConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	peer, ok := addr.(*replyAddr)
	if !ok {
		// Locally initiated packets (e.g. realm STUN) have no incoming path.
		return c.PacketConn.WriteTo(b, addr)
	}
	n, _, err := c.udp.WriteMsgUDP(b, peer.control, peer.UDPAddr)
	return n, err
}
