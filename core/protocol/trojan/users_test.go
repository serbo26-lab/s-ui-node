package trojan

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	protocol "github.com/sagernet/sing-box/transport/trojan"
	"github.com/sagernet/sing/common/auth"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

func TestTrojanSnapshotsRetainFallbackAndRejectRevokedCredentials(t *testing.T) {
	h := &Inbound{logger: logger.NOP()}
	fallbacks := 0
	fallback := adapter.NewUpstreamContextHandler(func(_ context.Context, conn net.Conn, _ adapter.InboundContext, _ N.CloseHandlerFunc) {
		fallbacks++
		_ = conn.Close()
	}, nil)
	service := protocol.NewService[string](adapter.NewUpstreamContextHandler(h.newConnection, h.newPacketConnection), fallback, h.logger)
	h.service.Store(&serviceSnapshot{service: service})
	user := option.TrojanUser{Name: "fixture", Password: "fixture-password"}
	if err := h.UpdateUsers([]option.TrojanUser{user}); err != nil {
		t.Fatal(err)
	}
	old := h.service.Load()
	var key string
	for identity := range old.users {
		key = identity
	}
	ctx := auth.ContextWithUser(context.Background(), key)
	if err := h.UpdateUsers([]option.TrojanUser{user, {Name: "another", Password: "another-password"}}); err != nil {
		t.Fatal(err)
	}
	if name, allowed := h.snapshotUser(ctx); !allowed || name != user.Name {
		t.Fatal("an unrelated edit invalidated unchanged credentials")
	}
	if err := h.UpdateUsers([]option.TrojanUser{user, user}); !errors.Is(err, protocol.ErrUserExists) {
		t.Fatal("duplicate username validation changed")
	}
	user.Password = "changed-password"
	if err := h.UpdateUsers([]option.TrojanUser{user}); err != nil {
		t.Fatal(err)
	}
	if _, allowed := h.snapshotUser(ctx); allowed {
		t.Fatal("old credentials remained valid for the same username")
	}
	if err := h.UpdateUsers(nil); err != nil {
		t.Fatal(err)
	}
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	_ = server.SetDeadline(time.Now().Add(2 * time.Second))
	closed := make(chan error, 1)
	done := make(chan error, 1)
	go func() {
		done <- old.service.NewConnection(context.Background(), server, M.Socksaddr{}, func(err error) { closed <- err })
	}()
	if err := protocol.ClientHandshake(client, protocol.Key("fixture-password"), M.ParseSocksaddr("127.0.0.1:80"), nil); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-closed:
		if err == nil {
			t.Fatal("revoked handshake was not rejected")
		}
	default:
		t.Fatal("revoked handshake was routed")
	}
	// An invalid password still takes the existing fallback, including after edits.
	other, inbound := net.Pipe()
	defer other.Close()
	defer inbound.Close()
	go func() {
		_, _ = other.Write(make([]byte, protocol.KeyLength))
	}()
	if err := h.service.Load().service.NewConnection(context.Background(), inbound, M.Socksaddr{}, nil); err != nil {
		t.Fatal(err)
	}
	if fallbacks != 1 {
		t.Fatal("fallback handler was lost after updating users")
	}
}
