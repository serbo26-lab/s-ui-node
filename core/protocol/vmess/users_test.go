package vmess

import (
	"bytes"
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	protocol "github.com/sagernet/sing-vmess"
	"github.com/sagernet/sing/common/auth"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type handshakeCapture struct {
	net.Conn
	packet bytes.Buffer
}

func (c *handshakeCapture) Write(p []byte) (int, error) { return c.packet.Write(p) }

func vmessPacket(t *testing.T, user option.VMessUser, clock func() time.Time) []byte {
	t.Helper()
	client, err := protocol.NewClient(user.UUID, "aes-128-gcm", user.AlterId, protocol.ClientWithTimeFunc(clock))
	if err != nil {
		t.Fatal(err)
	}
	capture := &handshakeCapture{}
	if _, err = client.DialConn(capture, M.ParseSocksaddr("127.0.0.1:80")); err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), capture.packet.Bytes()...)
}

func readVMessPacket(t *testing.T, snapshot *serviceSnapshot, packet []byte) error {
	t.Helper()
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	_ = server.SetDeadline(time.Now().Add(2 * time.Second))
	done := make(chan error, 1)
	go func() {
		done <- snapshot.service.NewConnection(context.Background(), server, M.Socksaddr{}, nil)
	}()
	if _, err := client.Write(packet); err != nil {
		t.Fatal(err)
	}
	return <-done
}

func vmessFixture(clock func() time.Time) (*Inbound, *atomic.Int64) {
	h := &Inbound{}
	accepted := &atomic.Int64{}
	handler := adapter.NewUpstreamContextHandler(func(ctx context.Context, conn net.Conn, _ adapter.InboundContext, _ N.CloseHandlerFunc) {
		if _, allowed := h.service.Load().users.Lookup(ctx); allowed {
			accepted.Add(1)
		}
		_ = conn.Close()
	}, nil)
	h.service.Store(&serviceSnapshot{service: protocol.NewService[string](handler, protocol.ServiceWithTimeFunc(clock))})
	return h, accepted
}

func TestVMessUpdatesPreserveReplayProtection(t *testing.T) {
	user := option.VMessUser{Name: "fixture", UUID: "11111111-1111-4111-8111-111111111111"}
	legacy := option.VMessUser{Name: "another", UUID: "22222222-2222-4222-8222-222222222222", AlterId: 1}
	h, accepted := vmessFixture(time.Now)
	if err := h.UpdateUsers([]option.VMessUser{user}); err != nil {
		t.Fatal(err)
	}
	packet := vmessPacket(t, user, time.Now)
	if err := readVMessPacket(t, h.service.Load(), packet); err != nil {
		t.Fatal(err)
	}
	for _, users := range [][]option.VMessUser{{user, legacy}, {}, {user, legacy}} {
		if err := h.UpdateUsers(users); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.refreshUserSnapshot(); err != nil {
		t.Fatal(err)
	}
	if err := readVMessPacket(t, h.service.Load(), packet); !errors.Is(err, protocol.ErrReplay) {
		t.Fatalf("replayed request after user edits: %v", err)
	}
	if err := readVMessPacket(t, h.service.Load(), vmessPacket(t, user, time.Now)); err != nil {
		t.Fatal(err)
	}
	if accepted.Load() != 2 {
		t.Fatalf("accepted %d handshakes, want 2", accepted.Load())
	}
}

func TestDelayedVMessHandshakeCannotUseRevokedSnapshot(t *testing.T) {
	user := option.VMessUser{Name: "fixture", UUID: "11111111-1111-4111-8111-111111111111"}
	h, accepted := vmessFixture(time.Now)
	if err := h.UpdateUsers([]option.VMessUser{user}); err != nil {
		t.Fatal(err)
	}
	old := h.service.Load()
	var key string
	for identity := range old.users {
		key = identity
	}
	ctx := auth.ContextWithUser(context.Background(), key)
	if err := h.UpdateUsers([]option.VMessUser{user, {Name: "another", UUID: "22222222-2222-4222-8222-222222222222"}}); err != nil {
		t.Fatal(err)
	}
	if name, allowed := h.service.Load().users.Lookup(ctx); !allowed || name != user.Name {
		t.Fatal("an unrelated edit invalidated unchanged credentials")
	}
	user.UUID = "33333333-3333-4333-8333-333333333333"
	if err := h.UpdateUsers([]option.VMessUser{user}); err != nil {
		t.Fatal(err)
	}
	if _, allowed := h.service.Load().users.Lookup(ctx); allowed {
		t.Fatal("changed credentials retained their previous identity")
	}
	if err := h.UpdateUsers(nil); err != nil {
		t.Fatal(err)
	}
	if err := readVMessPacket(t, old, vmessPacket(t, old.source[0], time.Now)); err != nil {
		t.Fatal(err)
	}
	if accepted.Load() != 0 {
		t.Fatal("revoked delayed handshake was routed")
	}
}

func TestVMessLegacyKeysRefreshWithoutMutatingActiveSnapshot(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().Unix())
	clock := func() time.Time { return time.Unix(now.Load(), 0) }
	user := option.VMessUser{Name: "fixture", UUID: "11111111-1111-4111-8111-111111111111", AlterId: 1}
	h, accepted := vmessFixture(clock)
	if err := h.UpdateUsers([]option.VMessUser{user}); err != nil {
		t.Fatal(err)
	}
	old := h.service.Load()
	now.Add(600)
	if err := h.refreshUserSnapshot(); err != nil {
		t.Fatal(err)
	}
	packet := vmessPacket(t, user, clock)
	if err := readVMessPacket(t, old, packet); err == nil {
		t.Fatal("refresh changed the old service's legacy keys")
	}
	if err := readVMessPacket(t, h.service.Load(), packet); err != nil {
		t.Fatal(err)
	}
	if accepted.Load() != 1 {
		t.Fatal("refreshed legacy credentials did not work")
	}
}

func TestVMessConcurrentUserEditsAndHandshakes(t *testing.T) {
	user := option.VMessUser{Name: "fixture", UUID: "11111111-1111-4111-8111-111111111111"}
	legacy := option.VMessUser{Name: "another", UUID: "22222222-2222-4222-8222-222222222222", AlterId: 1}
	h, accepted := vmessFixture(time.Now)
	if err := h.UpdateUsers([]option.VMessUser{user, legacy}); err != nil {
		t.Fatal(err)
	}
	var work sync.WaitGroup
	work.Go(func() {
		for i := 0; i < 30; i++ {
			users := []option.VMessUser{user}
			if i%2 == 0 {
				users = append(users, legacy)
			}
			if err := h.UpdateUsers(users); err != nil {
				t.Error(err)
			}
			if err := h.refreshUserSnapshot(); err != nil {
				t.Error(err)
			}
		}
	})
	for i := 0; i < 30; i++ {
		if err := readVMessPacket(t, h.service.Load(), vmessPacket(t, user, time.Now)); err != nil {
			t.Fatal(err)
		}
	}
	work.Wait()
	if accepted.Load() != 30 {
		t.Fatal("unchanged users lost access during edits")
	}
}
