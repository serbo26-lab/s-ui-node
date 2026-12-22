package core

import (
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type testOutbound struct {
	adapter.Outbound
	tag string
}

func (o *testOutbound) Tag() string { return o.tag }

func trackConn(t *testing.T, tracker *SessionTracker, inbound, user string) (net.Conn, net.Conn) {
	t.Helper()
	client, server := net.Pipe()
	metadata := adapter.InboundContext{
		Inbound:     inbound,
		User:        user,
		Source:      M.ParseSocksaddr("10.0.0.1:1234"),
		Destination: M.ParseSocksaddr("example.com:443"),
	}
	tracked := tracker.RoutedConnection(t.Context(), server, metadata, nil, &testOutbound{tag: "direct"})
	return client, tracked
}

func TestSessionTrackerCountsAndForgets(t *testing.T) {
	tracker := NewSessionTracker()
	client, tracked := trackConn(t, tracker, "in", "alice")
	defer client.Close()

	go func() {
		_, _ = client.Write([]byte("hello"))
	}()
	buffer := make([]byte, 5)
	if _, err := tracked.Read(buffer); err != nil {
		t.Fatal(err)
	}

	sessions := tracker.Sessions()
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	if sessions[0].User != "alice" || sessions[0].Inbound != "in" || sessions[0].Outbound != "direct" {
		t.Fatalf("unexpected session: %+v", sessions[0])
	}
	// The name the client asked for, not just the address it resolves to.
	if sessions[0].Domain != "example.com" {
		t.Fatalf("expected the destination domain, got %q", sessions[0].Domain)
	}
	if sessions[0].Upload != 5 {
		t.Fatalf("expected 5 bytes uploaded, got %d", sessions[0].Upload)
	}

	// The same bytes must reach the aggregate counters, which is what the stats
	// cron drains.
	stats := *tracker.GetStats()
	got := map[string]int64{}
	for _, stat := range stats {
		got[stat.Resource+"/"+stat.Tag] = stat.Traffic
	}
	for _, key := range []string{"inbound/in", "outbound/direct", "user/alice"} {
		if got[key] != 5 {
			t.Fatalf("expected 5 bytes for %s, got %d", key, got[key])
		}
	}

	// Draining is destructive.
	if stats := *tracker.GetStats(); len(stats) != 0 {
		t.Fatalf("expected no traffic on second drain, got %v", stats)
	}

	if err := tracked.Close(); err != nil {
		t.Fatal(err)
	}
	if sessions := tracker.Sessions(); len(sessions) != 0 {
		t.Fatalf("expected session to be gone after close, got %d", len(sessions))
	}
}

// Traffic of a session that ends mid-cycle still has to be billed.
func TestSessionTrackerKeepsTrafficOfClosedSession(t *testing.T) {
	tracker := NewSessionTracker()
	client, tracked := trackConn(t, tracker, "in", "alice")
	defer client.Close()

	go func() {
		_, _ = client.Write([]byte("hi"))
	}()
	buffer := make([]byte, 2)
	if _, err := tracked.Read(buffer); err != nil {
		t.Fatal(err)
	}
	tracked.Close()

	var total int64
	for _, stat := range *tracker.GetStats() {
		if stat.Resource == "user" && stat.Tag == "alice" {
			total += stat.Traffic
		}
	}
	if total != 2 {
		t.Fatalf("expected 2 bytes billed to alice, got %d", total)
	}
}

func TestSessionTrackerCloseByInboundUsers(t *testing.T) {
	tracker := NewSessionTracker()
	aliceClient, aliceConn := trackConn(t, tracker, "in", "alice")
	defer aliceClient.Close()
	bobClient, bobConn := trackConn(t, tracker, "in", "bob")
	defer bobClient.Close()
	otherClient, otherConn := trackConn(t, tracker, "other", "alice")
	defer otherClient.Close()
	defer otherConn.Close()

	closed := tracker.CloseByInboundUsers("in", map[string]struct{}{"bob": {}})
	if closed != 1 {
		t.Fatalf("expected 1 closed session, got %d", closed)
	}
	if _, err := aliceConn.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected alice's connection to be closed")
	}

	sessions := tracker.Sessions()
	if len(sessions) != 2 {
		t.Fatalf("expected 2 remaining sessions, got %d", len(sessions))
	}
	bobConn.Close()

	if tracker.CloseByInbound("other") != 1 {
		t.Fatal("expected the other inbound's session to be closed")
	}
}

func TestSessionTrackerCloseByInboundUser(t *testing.T) {
	tracker := NewSessionTracker()
	aliceClient, aliceConn := trackConn(t, tracker, "in", "alice")
	defer aliceClient.Close()
	bobClient, bobConn := trackConn(t, tracker, "in", "bob")
	defer bobClient.Close()
	defer bobConn.Close()
	otherClient, otherConn := trackConn(t, tracker, "other", "alice")
	defer otherClient.Close()
	defer otherConn.Close()

	// The cut is limited to the one user on the one inbound where the
	// credential changed.
	if closed := tracker.CloseByInboundUser("in", "alice"); closed != 1 {
		t.Fatalf("expected 1 closed session, got %d", closed)
	}
	if _, err := aliceConn.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected alice's connection to be closed")
	}
	if sessions := tracker.Sessions(); len(sessions) != 2 {
		t.Fatalf("expected 2 remaining sessions, got %d", len(sessions))
	}
	if tracker.CloseByInboundUser("in", "") != 0 {
		t.Fatal("expected an empty user name to close nothing")
	}
}

func TestSessionTrackerCloseByUser(t *testing.T) {
	tracker := NewSessionTracker()
	aliceOne, aliceConnOne := trackConn(t, tracker, "in", "alice")
	defer aliceOne.Close()
	aliceTwo, _ := trackConn(t, tracker, "other", "alice")
	defer aliceTwo.Close()
	bobClient, bobConn := trackConn(t, tracker, "in", "bob")
	defer bobClient.Close()
	defer bobConn.Close()

	// Every inbound, not just the one the client happens to be listed under.
	if closed := tracker.CloseByUser("alice"); closed != 2 {
		t.Fatalf("expected 2 closed sessions, got %d", closed)
	}
	if _, err := aliceConnOne.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected alice's connection to be closed")
	}
	if sessions := tracker.Sessions(); len(sessions) != 1 || sessions[0].User != "bob" {
		t.Fatalf("expected only bob to be left, got %+v", sessions)
	}
	if tracker.CloseByUser("alice") != 0 {
		t.Fatal("expected no sessions left for alice")
	}
}

func TestSessionTrackerRevocationWhileWrapping(t *testing.T) {
	tracker := NewSessionTracker()
	left, right := net.Pipe()
	session, _, _ := tracker.newSession(t.Context(), adapter.InboundContext{Inbound: "in", User: "retired"}, nil, nil, "tcp", left)
	tracker.CloseByUser("retired")
	defer right.Close()
	defer left.Close()
	if err := left.SetDeadline(session.CreatedAt); err == nil {
		t.Fatal("connection survived revocation while its wrapper was being installed")
	}
}

type transitionPacketConn struct {
	N.PacketConn
	closed bool
}

func (p *transitionPacketConn) Close() error {
	p.closed = true
	return nil
}

func TestSessionTrackerTransitionsRejectOnlyAffectedLogins(t *testing.T) {
	for _, outcome := range []string{"commit", "rollback"} {
		t.Run(outcome, func(t *testing.T) {
			tracker := NewSessionTracker()
			first := TrafficOwner{ID: 1, CreatedAt: 123, Name: "first"}
			second := TrafficOwner{ID: 2, CreatedAt: 123, Name: "second"}
			original := TrafficOwners{
				{"in", "removed"}:    first,
				{"in", "reassigned"}: first,
				{"in", "recreated"}:  first,
				{"in", "agent"}:      {LedgerID: "1:123", Name: "agent"},
				{"in", "stable"}:     first,
				{"in", "ambiguous"}:  {},
				{"other", "removed"}: second,
			}
			next := TrafficOwners{
				{"in", "added"}:      first,
				{"in", "reassigned"}: second,
				{"in", "recreated"}:  {ID: 1, CreatedAt: 456, Name: "first"},
				{"in", "agent"}:      {LedgerID: "2:123", Name: "agent"},
				{"in", "stable"}:     {ID: 1, CreatedAt: 123, Name: "renamed"},
				{"in", "ambiguous"}:  {},
				{"other", "removed"}: second,
			}
			tracker.SetTrafficOwners(original)
			prior, live := trackConn(t, tracker, "in", "stable")
			defer prior.Close()
			defer live.Close()
			previous := tracker.StageTrafficOwners(next)
			assertConnectionsDuringChange(t, tracker)
			// A connection entered while ownership changes stays rejected even
			// when finalisation races the caller's check of the result.
			delayed := &transitionPacketConn{}
			half, _, _ := tracker.newSession(t.Context(), adapter.InboundContext{Inbound: "in", User: "reassigned"}, nil, nil, "tcp", delayed)
			expected := first.Name
			if outcome == "commit" {
				tracker.SetTrafficOwners(next)
				expected = second.Name
			} else {
				tracker.SetTrafficOwners(previous)
			}
			if half.ID != 0 || len(tracker.Sessions()) != 1 || live.SetDeadline(time.Time{}) != nil {
				t.Fatal("pending connection escaped or stable connection was closed")
			}
			peer, conn := trackConn(t, tracker, "in", "reassigned")
			defer peer.Close()
			defer conn.Close()
			if conn.SetDeadline(time.Time{}) != nil || tracker.CloseByUser(expected) == 0 {
				t.Fatal("reconnection did not bind to the resolved owner")
			}
		})
	}
}

func assertConnectionsDuringChange(t *testing.T, tracker *SessionTracker) {
	t.Helper()
	for _, item := range []struct {
		inbound, login string
		reject         bool
	}{
		{"in", "removed", true}, {"in", "added", true}, {"in", "reassigned", true},
		{"in", "recreated", true}, {"in", "agent", true}, {"in", "stable", false},
		{"in", "ambiguous", false}, {"other", "removed", false}, {"in", "legacy", false}, {"in", "", false},
	} {
		peer, conn := trackConn(t, tracker, item.inbound, item.login)
		rejected := conn.SetDeadline(time.Time{}) != nil
		conn.Close()
		peer.Close()
		metadata := adapter.InboundContext{Inbound: item.inbound, User: item.login}
		packet := &transitionPacketConn{}
		wrapped := tracker.RoutedPacketConnection(t.Context(), packet, metadata, nil, nil)
		if rejected != item.reject || packet.closed != item.reject {
			t.Fatalf("%s/%s got closed TCP=%t UDP=%t, want %t", item.inbound, item.login, rejected, packet.closed, item.reject)
		}
		wrapped.Close()
	}

}

// stuckConn stands for a connection whose Close blocks on a write that the
// peer never takes, as a TLS connection's can. Only a write deadline frees it.
type stuckConn struct {
	net.Conn
	deadline chan struct{}
}

func (c *stuckConn) SetWriteDeadline(deadline time.Time) error {
	select {
	case c.deadline <- struct{}{}:
	default:
	}
	return c.Conn.SetWriteDeadline(deadline)
}

func (c *stuckConn) Close() error {
	<-c.deadline
	return c.Conn.Close()
}

// A connection whose close is stuck on its peer delays neither the caller,
// which holds the panel's database transaction, nor the closing of the other
// connections, and is itself closed once its write has been abandoned.
func TestSessionTrackerCloseDoesNotWaitForStuckConn(t *testing.T) {
	tracker := NewSessionTracker()
	stuckClient, stuckServer := net.Pipe()
	defer stuckClient.Close()
	metadata := adapter.InboundContext{Inbound: "in", User: "alice"}
	stuck := tracker.RoutedConnection(t.Context(), &stuckConn{Conn: stuckServer, deadline: make(chan struct{}, 1)}, metadata, nil, nil)
	otherClient, other := trackConn(t, tracker, "in", "alice")
	defer otherClient.Close()

	closed := make(chan int, 1)
	go func() {
		closed <- tracker.CloseByUser("alice")
	}()
	select {
	case count := <-closed:
		if count != 2 {
			t.Fatalf("expected 2 closed sessions, got %d", count)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("expected CloseByUser to return while a connection is still closing")
	}
	if _, err := other.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected the other connection to be closed")
	}
	if _, err := stuck.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected the stuck connection to be closed in the end")
	}
}

// closeRecorder stands in for a connection and records only that Close ran.
type closeRecorder struct {
	net.Conn
	closed atomic.Bool
}

func (c *closeRecorder) Close() error {
	c.closed.Store(true)
	return nil
}

// Whatever a sweep removes from the tracker it must also close, even a session
// being opened while the sweep runs: removed but left open, it is beyond every
// later disconnect, disable or delete, and the user keeps that connection.
func TestSessionTrackerClosesSessionsOpenedDuringSweep(t *testing.T) {
	tracker := NewSessionTracker()
	metadata := adapter.InboundContext{Inbound: "in", User: "alice"}
	outbound := &testOutbound{tag: "direct"}

	stop := make(chan struct{})
	var sweeping sync.WaitGroup
	sweeping.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				tracker.CloseByUser("alice")
			}
		}
	})
	var opening sync.WaitGroup
	conns := make([][]*closeRecorder, 4)
	for i := range conns {
		opening.Go(func() {
			for range 5000 {
				conn := &closeRecorder{}
				tracker.RoutedConnection(t.Context(), conn, metadata, nil, outbound)
				conns[i] = append(conns[i], conn)
			}
		})
	}
	opening.Wait()
	close(stop)
	sweeping.Wait()
	tracker.CloseByUser("alice")

	open := 0
	for _, opened := range conns {
		for _, conn := range opened {
			if !conn.closed.Load() {
				open++
			}
		}
	}
	if open != 0 {
		t.Fatalf("%d connections were dropped by the tracker without being closed", open)
	}
}
