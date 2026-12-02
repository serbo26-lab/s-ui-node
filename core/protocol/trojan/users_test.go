package trojan

import (
	"bytes"
	"context"
	"errors"
	"net"
	"testing"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	protocol "github.com/sagernet/sing-box/transport/trojan"
	"github.com/sagernet/sing/common/auth"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type packetConn struct {
	net.Conn
	packet bytes.Buffer
}

func (c *packetConn) Read(p []byte) (int, error)  { return c.packet.Read(p) }
func (c *packetConn) Write(p []byte) (int, error) { return c.packet.Write(p) }
func (c *packetConn) Close() error                { return nil }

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
	if name, allowed := h.service.Load().users.Lookup(ctx); !allowed || name != user.Name {
		t.Fatal("an unrelated edit invalidated unchanged credentials")
	}
	if err := h.UpdateUsers([]option.TrojanUser{user, user}); !errors.Is(err, protocol.ErrUserExists) {
		t.Fatal("duplicate username validation changed")
	}
	user.Password = "changed-password"
	if err := h.UpdateUsers([]option.TrojanUser{user}); err != nil {
		t.Fatal(err)
	}
	if _, allowed := h.service.Load().users.Lookup(ctx); allowed {
		t.Fatal("old credentials remained valid for the same username")
	}
	if err := h.UpdateUsers(nil); err != nil {
		t.Fatal(err)
	}
	packet := &packetConn{}
	if err := protocol.ClientHandshake(packet, protocol.Key("fixture-password"), M.ParseSocksaddr("127.0.0.1:80"), nil); err != nil {
		t.Fatal(err)
	}
	var rejected error
	if err := old.service.NewConnection(context.Background(), packet, M.Socksaddr{}, func(err error) { rejected = err }); err != nil {
		t.Fatal(err)
	}
	if rejected == nil {
		t.Fatal("revoked handshake was routed")
	}
	// An invalid password still takes the existing fallback, including after edits.
	invalid := &packetConn{}
	_, _ = invalid.Write(make([]byte, protocol.KeyLength))
	if err := h.service.Load().service.NewConnection(context.Background(), invalid, M.Socksaddr{}, nil); err != nil {
		t.Fatal(err)
	}
	if fallbacks != 1 {
		t.Fatal("fallback handler was lost after updating users")
	}
}
