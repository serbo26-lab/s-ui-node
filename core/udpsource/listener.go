// Package udpsource preserves the local destination of a UDP listener in replies.
package udpsource

import (
	"errors"
	"net"
	"net/netip"
	"sync"

	"github.com/sagernet/sing-box/common/listener"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type PacketHandler func(*buf.Buffer, M.Socksaddr, N.PacketWriter)

// Listener keeps the upstream TCP setup, interface binding and network namespace.
// All local UDP addresses share one socket; each session receives its own writer.
type Listener struct {
	*listener.Listener
	options  listener.Options
	handler  PacketHandler
	udp      *net.UDPConn
	done     chan struct{}
	close    sync.Once
	closeErr error
}

func New(options listener.Options, handler PacketHandler) *Listener {
	l := &Listener{options: options, handler: handler}
	if sourceAware {
		options.Network = nil
		for _, network := range l.options.Network {
			if network != N.NetworkUDP {
				options.Network = append(options.Network, network)
			}
		}
	} else {
		options.PacketHandler = packetForwarder{l}
		options.ThreadUnsafePacketWriter = true
	}
	l.Listener = listener.New(options)
	return l
}

func (l *Listener) Start() error {
	if err := l.Listener.Start(); err != nil {
		return err
	}
	if !sourceAware {
		return nil
	}
	for _, network := range l.options.Network {
		if network == N.NetworkUDP {
			return l.startUDP()
		}
	}
	return nil
}

func (l *Listener) startUDP() error {
	conn, err := l.Listener.ListenUDPWithConfig(net.ListenConfig{Control: enableSource})
	if err != nil {
		return errors.Join(err, l.Listener.Close())
	}
	l.udp = conn.(*net.UDPConn)
	l.done = make(chan struct{})
	go l.readPackets()
	return nil
}

func (l *Listener) readPackets() {
	defer close(l.done)
	defer l.udp.Close()
	oob := make([]byte, 256)
	for {
		buffer := buf.NewPacket()
		n, oobN, flags, source, err := l.udp.ReadMsgUDPAddrPort(buffer.FreeBytes(), oob)
		if err != nil {
			buffer.Release()
			if !errors.Is(err, net.ErrClosed) {
				l.options.Logger.Error("udp listener: ", err)
			}
			return
		}
		control, err := replyControl(oob[:oobN], flags)
		if err != nil {
			buffer.Release()
			l.options.Logger.Error("udp destination: ", err)
			continue
		}
		buffer.Truncate(n)
		l.handler(buffer, M.SocksaddrFromNetIP(source).Unwrap(), &packetWriter{l.udp, control})
	}
}

func (l *Listener) Close() error {
	l.close.Do(func() {
		l.closeErr = l.Listener.Close()
		if l.done != nil {
			<-l.done
		}
	})
	return l.closeErr
}

type packetWriter struct {
	conn *net.UDPConn
	oob  []byte
}

func (w *packetWriter) WritePacket(buffer *buf.Buffer, destination M.Socksaddr) error {
	defer buffer.Release()
	if !destination.Addr.IsValid() {
		return net.InvalidAddrError("UDP response requires an IP address")
	}
	_, _, err := w.conn.WriteMsgUDPAddrPort(buffer.Bytes(), w.oob, netip.AddrPortFrom(destination.Addr, destination.Port))
	return err
}

type packetForwarder struct{ listener *Listener }

func (f packetForwarder) NewPacket(buffer *buf.Buffer, source M.Socksaddr) {
	f.listener.handler(buffer, source, f.listener.Listener.PacketWriter())
}
