package core

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/alireza0/s-ui/core/authsnapshot"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/auth"
)

func boundGrant(t *testing.T, users authsnapshot.Users, key, name string) context.Context {
	t.Helper()
	ctx := auth.ContextWithUser(t.Context(), key)
	metadata := adapter.InboundContext{}
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	ctx, user, ok := users.Bind(ctx, conn, &metadata, nil)
	if !ok || user != name || metadata.User != name {
		t.Fatal("expected a bound grant with the accounting name")
	}
	return ctx
}

func checkGrantRoutes(t *testing.T, tracker *SessionTracker, ctx context.Context, user string, allowed bool) {
	t.Helper()
	meta := adapter.InboundContext{Inbound: "in", User: user}
	left, right := net.Pipe()
	defer right.Close()
	stream := tracker.RoutedConnection(ctx, left, meta, nil, nil)
	defer stream.Close()
	packet := &transitionPacketConn{}
	udp := tracker.RoutedPacketConnection(ctx, packet, meta, nil, nil)
	defer udp.Close()
	live := left.SetDeadline(time.Time{}) == nil
	if live != allowed || packet.closed == allowed {
		t.Fatalf("TCP open=%v, UDP closed=%v, want admission=%v", live, packet.closed, allowed)
	}
	want := 0
	if allowed {
		want = 2
	}
	if len(tracker.Sessions()) != want {
		t.Fatal("unexpected sessions after admission")
	}
}

func TestSessionTrackerRejectsRevokedPendingRoutes(t *testing.T) {
	tracker := NewSessionTracker()
	initial := authsnapshot.Begin(nil, 2)
	key := initial.Add("retiring", "credential")
	neighborKey := initial.Add("stable", "other")
	users := initial.Commit()
	pending := boundGrant(t, users, key, "retiring")
	neighbor := boundGrant(t, users, neighborKey, "stable")

	change := authsnapshot.Begin(users, 1)
	change.Add("stable", "other")
	users = change.Commit()
	tracker.CloseByInboundUsers("in", map[string]struct{}{"stable": {}})
	checkGrantRoutes(t, tracker, pending, "retiring", false)
	checkGrantRoutes(t, tracker, neighbor, "stable", true)

	restore := authsnapshot.Begin(users, 2)
	restore.Add("stable", "other")
	freshKey := restore.Add("retiring", "credential")
	users = restore.Commit()
	if _, ok := users.Lookup(auth.ContextWithUser(t.Context(), key)); ok {
		t.Fatal("an earlier handshake became valid again")
	}
	fresh := boundGrant(t, users, freshKey, "retiring")
	checkGrantRoutes(t, tracker, pending, "retiring", false)
	checkGrantRoutes(t, tracker, fresh, "retiring", true)
	checkGrantRoutes(t, tracker, neighbor, "stable", true)
	tracker.CloseByUser("retiring")
	checkGrantRoutes(t, tracker, fresh, "retiring", true)
}

func TestSessionTrackerConcurrentGrantRemoval(t *testing.T) {
	for range 32 {
		tracker := NewSessionTracker()
		change := authsnapshot.Begin(nil, 1)
		key := change.Add("member", "credential")
		users := change.Commit()
		ctx := boundGrant(t, users, key, "member")
		metadata := adapter.InboundContext{Inbound: "in", User: "member"}
		left, right := net.Pipe()
		result := make(chan net.Conn, 1)
		go func() {
			result <- tracker.RoutedConnection(ctx, left, metadata, nil, nil)
		}()
		authsnapshot.Begin(users, 0).Commit()
		tracker.CloseByInboundUsers("in", nil)
		route := <-result
		open := left.SetDeadline(time.Time{}) == nil
		_ = route.Close()
		_ = right.Close()
		if open || len(tracker.Sessions()) != 0 {
			t.Fatal("registration and revocation left an open connection")
		}
	}
}
