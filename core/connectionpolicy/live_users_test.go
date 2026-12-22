//go:build with_quic

package connectionpolicy_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/alireza0/s-ui/core"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

func TestLiveUserUpdatesPreserveActiveSessions(t *testing.T) {
	for _, name := range []string{"hysteria", "hysteria2", "tuic", "anytls"} {
		t.Run(name, func(t *testing.T) { testLiveUserUpdate(t, name) })
	}
}

func testLiveUserUpdate(t *testing.T, name string) {
	t.Helper()
	server, client := nativeProxyOptions(t, name)
	keep := server["users"].([]any)[0].(map[string]any)
	password := "password"
	if name == "hysteria" {
		password = "auth_str"
	}
	changed := map[string]any{"name": "changed", password: "first-test-secret"}
	if name == "tuic" {
		changed["uuid"] = "22222222-2222-4222-8222-222222222222"
	}
	replacement := maps.Clone(changed)
	replacement[password] = "second-test-secret"
	server["users"] = []any{keep, changed}

	listener := core.NewCore()
	runCore(t, listener, []any{server}, []any{map[string]any{"type": "direct", "tag": "direct"}})
	initial := inboundUsersConfig(t, server, keep, changed)
	updated := inboundUsersConfig(t, server, keep, replacement)
	echo, _ := echoServer(t)

	// Distinct outbounds create independent transport sessions during updates.
	const handshakes = 8
	var outbounds []any
	for index := range handshakes + 1 {
		config := maps.Clone(client)
		config["tag"] = fmt.Sprintf("keep-%d", index)
		outbounds = append(outbounds, config)
	}
	for _, user := range []map[string]any{changed, replacement} {
		config := maps.Clone(client)
		config["tag"] = user[password]
		config[password] = user[password]
		if name == "tuic" {
			config["uuid"] = user["uuid"]
		}
		outbounds = append(outbounds, config)
	}
	connector := core.NewCore()
	runCore(t, connector, nil, outbounds)
	peer := func(tag string) adapter.Outbound {
		outbound, ok := connector.GetInstance().Outbound().Outbound(tag)
		if !ok {
			t.Fatalf("missing outbound %q", tag)
		}
		return outbound
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	anchor, err := peer("keep-0").DialContext(ctx, "tcp", M.ParseSocksaddr(echo))
	if err != nil {
		t.Fatal(err)
	}
	defer anchor.Close()
	if err := exchangeLiveUserData(anchor); err != nil {
		t.Fatal(err)
	}
	assertLiveUser(t, ctx, peer("first-test-secret"), echo, true)

	peers := make([]adapter.Outbound, 0, handshakes)
	for index := 1; index <= handshakes; index++ {
		peers = append(peers, peer(fmt.Sprintf("keep-%d", index)))
	}
	assertConcurrentUserUpdates(t, ctx, listener, peers, echo, initial, updated)
	if err := replaceLiveUsers(listener, updated); err != nil {
		t.Fatal(err)
	}
	listener.CloseInboundUserSessions("access", map[string]struct{}{"user": {}})
	if err := exchangeLiveUserData(anchor); err != nil {
		t.Fatalf("unaffected session lost after update: %v", err)
	}
	assertLiveUser(t, ctx, peer("second-test-secret"), echo, true)
	assertLiveUser(t, ctx, peer("first-test-secret"), echo, false)
}

func inboundUsersConfig(t *testing.T, server, first, second map[string]any) []byte {
	t.Helper()
	config := maps.Clone(server)
	config["users"] = []any{first, second}
	body, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func assertConcurrentUserUpdates(t *testing.T, ctx context.Context, listener *core.Core, peers []adapter.Outbound, echo string, before, after []byte) {
	t.Helper()
	start := make(chan struct{})
	result := make(chan error, len(peers)+1)
	var clients sync.WaitGroup
	for _, peer := range peers {
		clients.Go(func() {
			<-start
			result <- probeLiveUser(ctx, peer, echo)
		})
	}
	clientsDone := make(chan struct{})
	go func() { clients.Wait(); close(clientsDone) }()
	go func() {
		<-start
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		for {
			if err := replaceLiveUsers(listener, after); err != nil {
				result <- err
				return
			}
			before, after = after, before
			select {
			case <-clientsDone:
				result <- nil
				return
			case <-ctx.Done():
				result <- ctx.Err()
				return
			case <-ticker.C:
			}
		}
	}()
	close(start)
	for range len(peers) + 1 {
		if err := <-result; err != nil {
			t.Error(err)
		}
	}
}

func replaceLiveUsers(instance *core.Core, config []byte) error {
	ok, err := instance.UpdateInboundUsers(config)
	if err == nil && !ok {
		return errors.New("inbound did not support a live user update")
	}
	return err
}

func assertLiveUser(t *testing.T, ctx context.Context, peer adapter.Outbound, echo string, allowed bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := probeLiveUser(ctx, peer, echo); (err == nil) != allowed {
		t.Fatalf("expected access %v, got %v", allowed, err)
	}
}

func probeLiveUser(ctx context.Context, peer adapter.Outbound, echo string) error {
	conn, err := peer.DialContext(ctx, "tcp", M.ParseSocksaddr(echo))
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	return exchangeLiveUserData(conn)
}

func exchangeLiveUserData(conn net.Conn) error {
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte{42}); err != nil {
		return err
	}
	var reply [1]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return err
	}
	if reply[0] != 42 {
		return fmt.Errorf("unexpected reply: %d", reply[0])
	}
	return nil
}

// A panel name can be somebody else's login. Changes to that panel client
// must not kick this session, even though its protocol login matches.
func TestPanelSessionControlUsesOwnerAliases(t *testing.T) {
	server, client := nativeProxyOptions(t, "anytls")
	listener := core.NewCore()
	runCore(t, listener, []any{server}, []any{map[string]any{"type": "direct", "tag": "direct"}})
	listener.GetInstance().SessionTracker().SetTrafficOwners(core.TrafficOwners{
		{Inbound: "access", Login: "user"}: {ID: 1, Name: "customer"},
		{Inbound: "other", Login: "user"}:  {ID: 2, Name: "user"},
	})
	connector := core.NewCore()
	runCore(t, connector, nil, []any{client})
	peer, found := connector.GetInstance().Outbound().Outbound("access")
	if !found {
		t.Fatal("missing test outbound")
	}
	echo, _ := echoServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, err := peer.DialContext(ctx, "tcp", M.ParseSocksaddr(echo))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := exchangeLiveUserData(conn); err != nil {
		t.Fatal(err)
	}
	if listener.CloseInboundUserSessions("access", map[string]struct{}{"customer": {}}) != 0 ||
		listener.KickUserSessions("user") != 0 {
		t.Fatal("another owner's update cut the carrier")
	}
	if err := exchangeLiveUserData(conn); err != nil {
		t.Fatal(err)
	}
	if listener.KickUserSessions("customer") != 1 {
		t.Fatal("failed to kick the owner's protocol login")
	}
}
