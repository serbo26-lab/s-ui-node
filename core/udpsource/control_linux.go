package udpsource

import (
	"errors"
	"syscall"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"
)

const sourceAware = true

func enableSource(_, _ string, raw syscall.RawConn) error {
	var result error
	err := raw.Control(func(fd uintptr) {
		result = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_PKTINFO, 1)
		if result != nil {
			return
		}
		address, err := unix.Getsockname(int(fd))
		if err != nil {
			result = err
			return
		}
		if _, ok := address.(*unix.SockaddrInet6); ok {
			result = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_RECVPKTINFO, 1)
		}
	})
	return errors.Join(err, result)
}

func replyControl(oob []byte, flags int) ([]byte, error) {
	if flags&(unix.MSG_CTRUNC|unix.MSG_TRUNC) != 0 {
		return nil, errors.New("truncated UDP packet or control message")
	}
	var v4 ipv4.ControlMessage
	if err := v4.Parse(oob); err != nil {
		return nil, err
	}
	if v4.Dst != nil {
		return (&ipv4.ControlMessage{Src: v4.Dst, IfIndex: v4.IfIndex}).Marshal(), nil
	}
	var v6 ipv6.ControlMessage
	if err := v6.Parse(oob); err != nil {
		return nil, err
	}
	if v6.Dst != nil {
		return (&ipv6.ControlMessage{Src: v6.Dst, IfIndex: v6.IfIndex}).Marshal(), nil
	}
	return nil, errors.New("missing UDP destination address")
}
