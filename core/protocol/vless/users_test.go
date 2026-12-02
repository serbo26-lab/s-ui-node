package vless

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/option"
	vmess "github.com/sagernet/sing-vmess"
	protocol "github.com/sagernet/sing-vmess/vless"
	"github.com/sagernet/sing/common/auth"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
)

func TestDelayedVLESSHandshakeCannotUseRevokedSnapshot(t *testing.T) {
	h := &Inbound{logger: logger.NOP()}
	user := option.VLESSUser{Name: "fixture", UUID: "11111111-1111-4111-8111-111111111111"}
	if err := h.UpdateUsers([]option.VLESSUser{user}); err != nil {
		t.Fatal(err)
	}
	snapshot := h.service.Load()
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
		done <- snapshot.service.NewConnection(context.Background(), server, M.Socksaddr{}, func(err error) { closed <- err })
	}()
	request := protocol.Request{UUID: uuid.FromStringOrNil(user.UUID), Command: vmess.CommandTCP, Destination: M.ParseSocksaddr("127.0.0.1:80")}
	if err := protocol.WriteRequest(client, request, nil); err != nil {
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
		t.Fatal("delayed handshake was routed after revocation")
	}
}

func TestVLESSSnapshotRetainsOnlyUnchangedCredentials(t *testing.T) {
	h := &Inbound{logger: logger.NOP()}
	user := option.VLESSUser{Name: "fixture", UUID: "11111111-1111-4111-8111-111111111111"}
	if err := h.UpdateUsers([]option.VLESSUser{user}); err != nil {
		t.Fatal(err)
	}
	var key string
	for identity := range h.service.Load().users {
		key = identity
	}
	ctx := auth.ContextWithUser(context.Background(), key)
	if err := h.UpdateUsers([]option.VLESSUser{user, {Name: "another", UUID: "22222222-2222-4222-8222-222222222222"}}); err != nil {
		t.Fatal(err)
	}
	if name, allowed := h.service.Load().users.Lookup(ctx); !allowed || name != user.Name {
		t.Fatal("adding another user invalidated an unchanged user's snapshot")
	}
	user.UUID = "33333333-3333-4333-8333-333333333333"
	if err := h.UpdateUsers([]option.VLESSUser{user}); err != nil {
		t.Fatal(err)
	}
	if _, allowed := h.service.Load().users.Lookup(ctx); allowed {
		t.Fatal("old credentials remained valid for the same username")
	}
}
