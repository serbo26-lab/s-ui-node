package runtime

import (
	"github.com/sagernet/sing/common/buf"
	N "github.com/sagernet/sing/common/network"
)

// Protocols can expose half-close only after writing their handshake.
func (c *stream) nativeHalfWriter() N.WriteCloser {
	writer, _ := N.UnwrapCountWriter(c.ExtendedConn, nil)
	closer, _ := N.UnwrapWriter(writer).(N.WriteCloser)
	return closer
}

func (c *stream) WriterReplaceable() bool {
	if c.halfWriter.Load() != nil {
		return true
	}
	// Capability queries also run while the opposite copy loop is in I/O.
	// Never read mutable protocol handshake state concurrently with either side.
	if !c.readMu.TryLock() {
		return false
	}
	defer c.readMu.Unlock()
	if !c.writeMu.TryLock() {
		return false
	}
	defer c.writeMu.Unlock()
	if c.closed.Load() {
		return false
	}
	if closer := c.nativeHalfWriter(); closer != nil {
		c.halfWriter.Store(&halfCloseWriter{stream: c, closer: closer})
		return true
	}
	return false
}

// Unwrapping may discover a newly available half-close, but never raw data I/O.
func (c *stream) UpstreamWriter() any {
	if writer := c.halfWriter.Load(); writer != nil {
		return writer
	}
	return nil
}

type halfCloseStream struct {
	*stream
	closer N.WriteCloser
}

func (c *halfCloseStream) CloseWrite() error { return c.closer.CloseWrite() }

type halfCloseWriter struct {
	stream *stream
	closer N.WriteCloser
}

func (w *halfCloseWriter) Write(data []byte) (int, error) { return w.stream.Write(data) }
func (w *halfCloseWriter) WriteBuffer(buffer *buf.Buffer) error {
	return w.stream.WriteBuffer(buffer)
}
func (w *halfCloseWriter) CloseWrite() error { return w.closer.CloseWrite() }
func (w *halfCloseWriter) CreateVectorisedWriter() (N.VectorisedWriter, bool) {
	return w.stream.CreateVectorisedWriter()
}
func (w *halfCloseWriter) FrontHeadroom() int { return N.CalculateFrontHeadroom(w.stream.ExtendedConn) }
func (w *halfCloseWriter) RearHeadroom() int  { return N.CalculateRearHeadroom(w.stream.ExtendedConn) }
func (w *halfCloseWriter) WriterMTU() int     { return w.stream.WriterMTU() }
