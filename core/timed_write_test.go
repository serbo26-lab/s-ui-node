package core

import (
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// A client can receive a transfer before the sender resumes from Write.
type delayedWrite struct {
	net.Conn
	release chan struct{}
}

func (c *delayedWrite) Write(data []byte) (int, error) {
	n, err := c.Conn.Write(data)
	<-c.release
	return n, err
}

func TestTrafficPeriodBeforeDelayedWriteReturns(t *testing.T) {
	tracker := NewSessionTracker()
	tracker.SetTrafficOwners(TrafficOwners{{"in", "user"}: {Name: "user", LedgerID: "1:100"}})
	local, remote := net.Pipe()
	defer remote.Close()
	gate := &delayedWrite{Conn: local, release: make(chan struct{})}
	tracked := tracker.RoutedConnection(t.Context(), gate, adapter.InboundContext{Inbound: "in", User: "user"}, nil, nil)
	defer tracked.Close()
	done := make(chan error, 1)
	go func() { _, err := bufio.Copy(tracked, strings.NewReader(strings.Repeat("x", 1024))); done <- err }()
	_ = remote.SetDeadline(time.Now().Add(5 * time.Second))
	_, err := io.ReadFull(remote, make([]byte, 1024))
	cutoff := model.UsageTimeNS()
	before, pending := tracker.GetTimedStats()
	close(gate.release)
	if len(*before) != 0 || pending["1:100"] <= 0 || pending["1:100"] >= cutoff {
		t.Fatal("snapshot did not identify an unfinished write")
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, row := range *tracker.GetStats() {
		if row.LedgerID != "1:100" {
			continue
		}
		if row.Traffic != 1024 || row.Direction || row.UsageHistory == nil || len(*row.UsageHistory) != 1 {
			t.Fatalf("wrong transfer %+v", row)
		}
		if delta := (*row.UsageHistory)[0].First - cutoff; delta >= 0 {
			t.Fatalf("1024 bytes delivered before reset were attributed %d ns after the reset", delta)
		}
		return
	}
	t.Fatal("missing transfer")
}

type timingSink struct {
	N.ExtendedConn
	err error
}

func (s *timingSink) Write(data []byte) (int, error)                  { return len(data) - 1, io.ErrShortWrite }
func (s *timingSink) WritePacket(b *buf.Buffer, _ M.Socksaddr) error  { b.Release(); return s.err }
func (s *timingSink) WriteVectorised(b []*buf.Buffer) error           { buf.ReleaseMulti(b); return s.err }
func (s *timingSink) WriteConnectedPacketBatch(b []*buf.Buffer) error { return s.WriteVectorised(b) }
func (s *timingSink) WritePacketBatch(b []*buf.Buffer, _ []M.Socksaddr) error {
	return s.WriteVectorised(b)
}
func (*timingSink) ReadPacket(*buf.Buffer) (M.Socksaddr, error) { return M.Socksaddr{}, io.EOF }
func TestTrafficTimedVectorsPacketsAndPartialWrite(t *testing.T) {
	sink := &timingSink{}
	m := new(timedUsage)
	c := &timedConn{sink, m}
	if n, err := c.Write(make([]byte, 6)); n != 5 || err != io.ErrShortWrite {
		t.Fatal("short write changed")
	}
	v, ok := c.CreateVectorisedWriter()
	if !ok {
		t.Fatal("no vector writer")
	}
	u := &timedPacketConn{sink, m}
	p, ok := u.CreatePacketBatchWriter()
	if !ok {
		t.Fatal("no datagram batch writer")
	}
	connected, ok := u.CreateConnectedPacketBatchWriter()
	if !ok {
		t.Fatal("no connected batch writer")
	}
	batch := func() []*buf.Buffer { return []*buf.Buffer{buf.As([]byte("abcd")), buf.As([]byte("xy"))} }
	for _, want := range []error{nil, io.ErrClosedPipe} {
		sink.err = want
		if v.WriteVectorised(batch()) != want || u.WritePacket(buf.As([]byte("abc")), M.Socksaddr{}) != want || p.WritePacketBatch(batch(), make([]M.Socksaddr, 2)) != want || connected.WriteConnectedPacketBatch(batch()) != want {
			t.Fatal("write error lost")
		}
	}
	rows := m.drain(nil, TrafficOwner{LedgerID: "1:100"}, nil)
	if len(m.pending) != 0 || len(rows) != 1 || rows[0].Traffic != 5+6+3+6+6 {
		t.Fatal("unsuccessful bytes billed or writes still pending", rows)
	}
}
