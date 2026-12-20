package core

import (
	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// sing's copy loop can report counts after both sides of a transfer finish.
// Keep the remote meter at the client I/O boundary. Count uploads on read and
// timestamp downloads before writing, then commit only the bytes that succeeded.
// No history lock is held while a transport waits for a peer.
type timedConn struct {
	N.ExtendedConn
	meter *timedUsage
}

func (c *timedConn) Upstream() any { return c.ExtendedConn }

func (c *timedConn) CloseWrite() error {
	writer, _ := N.UnwrapCountWriter(c.ExtendedConn, nil)
	if closer, ok := N.UnwrapWriter(writer).(N.WriteCloser); ok {
		return closer.CloseWrite()
	}
	// Match CopyConn's normal fallback when the transport has no half-close.
	return c.Close()
}

func (c *timedConn) Write(data []byte) (int, error) {
	started := c.meter.beginWrite()
	n, err := c.ExtendedConn.Write(data)
	c.meter.endWrite(started, int64(n))
	return n, err
}

func (c *timedConn) WriteBuffer(b *buf.Buffer) error {
	started, n := c.meter.beginWrite(), b.Len()
	return c.meter.writeResult(started, n, c.ExtendedConn.WriteBuffer(b))
}

func (c *timedConn) CreateVectorisedWriter() (N.VectorisedWriter, bool) {
	writer, ok := bufio.CreateVectorisedWriter(c.ExtendedConn)
	if !ok {
		return nil, false
	}
	return &timedVectorWriter{writer, c.meter}, true
}

type timedVectorWriter struct {
	writer N.VectorisedWriter
	meter  *timedUsage
}

func (w *timedVectorWriter) WriteVectorised(b []*buf.Buffer) error {
	started, n := w.meter.beginWrite(), buf.LenMulti(b)
	return w.meter.writeResult(started, n, w.writer.WriteVectorised(b))
}

type timedPacketConn struct {
	N.PacketConn
	meter *timedUsage
}

func (c *timedPacketConn) Upstream() any { return c.PacketConn }

func (c *timedPacketConn) WritePacket(b *buf.Buffer, destination M.Socksaddr) error {
	started, n := c.meter.beginWrite(), b.Len()
	return c.meter.writeResult(started, n, c.PacketConn.WritePacket(b, destination))
}

func (c *timedPacketConn) CreatePacketBatchWriter() (N.PacketBatchWriter, bool) {
	writer, ok := bufio.CreatePacketBatchWriter(c.PacketConn)
	if !ok {
		return nil, false
	}
	return &timedPacketBatchWriter{writer, c.meter}, true
}

type timedPacketBatchWriter struct {
	writer N.PacketBatchWriter
	meter  *timedUsage
}

func (w *timedPacketBatchWriter) WritePacketBatch(b []*buf.Buffer, destinations []M.Socksaddr) error {
	started, n := w.meter.beginWrite(), buf.LenMulti(b)
	return w.meter.writeResult(started, n, w.writer.WritePacketBatch(b, destinations))
}

func (c *timedPacketConn) CreateConnectedPacketBatchWriter() (N.ConnectedPacketBatchWriter, bool) {
	writer, ok := bufio.CreateConnectedPacketBatchWriter(c.PacketConn)
	if !ok {
		return nil, false
	}
	return &timedConnectedBatchWriter{writer, c.meter}, true
}

type timedConnectedBatchWriter struct {
	writer N.ConnectedPacketBatchWriter
	meter  *timedUsage
}

func (w *timedConnectedBatchWriter) WriteConnectedPacketBatch(b []*buf.Buffer) error {
	started, n := w.meter.beginWrite(), buf.LenMulti(b)
	return w.meter.writeResult(started, n, w.writer.WriteConnectedPacketBatch(b))
}

func (u *timedUsage) writeResult(started int64, n int, err error) error {
	if err != nil {
		n = 0
	}
	u.endWrite(started, int64(n))
	return err
}
