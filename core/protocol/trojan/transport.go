package trojan

import (
	"io"
	"net"

	"github.com/sagernet/sing-box/transport/trojan"
	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
)

// Transport readers may return only the bytes buffered during HTTP hijacking.
// The native service expects its first Read to contain the complete key.
func readTransportKey(conn net.Conn) (net.Conn, error) {
	var key [trojan.KeyLength]byte
	if _, err := io.ReadFull(conn, key[:]); err != nil {
		return conn, err
	}
	return bufio.NewCachedConn(conn, buf.As(key[:]).ToOwned()), nil
}
