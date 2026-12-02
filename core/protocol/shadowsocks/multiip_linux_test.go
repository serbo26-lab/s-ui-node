package shadowsocks_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/logger"
	"github.com/op/go-logging"
	"github.com/sagernet/sing-shadowsocks/shadowaead_2022"
	N "github.com/sagernet/sing/common/network"
)

func TestUDPUsersShareOneListenerAcrossLocalAddresses(t *testing.T) {
	logger.InitLogger(logging.ERROR)
	const method = "2022-blake3-aes-256-gcm"
	key := func() string {
		value := make([]byte, 32)
		if _, err := rand.Read(value); err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(value)
	}
	serverKey, userKey := key(), key()
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := probe.LocalAddr().(*net.UDPAddr).Port
	_ = probe.Close()
	config, err := json.Marshal(map[string]any{
		"log": map[string]any{"disabled": true},
		"inbounds": []any{map[string]any{"type": "shadowsocks", "tag": "proxy", "listen": "::", "listen_port": port,
			"network": "udp", "method": method, "password": serverKey,
			"users": []any{map[string]any{"name": "client", "password": userKey}}}},
		"outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	instance := core.NewCoreWithContext(context.Background())
	if err := instance.Start(config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = instance.Stop() })
	echo, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = echo.Close() })
	go func() {
		var payload [128]byte
		for {
			n, source, err := echo.ReadFromUDPAddrPort(payload[:])
			if err != nil {
				return
			}
			_, _ = echo.WriteToUDPAddrPort(payload[:n], source)
		}
	}()
	clients := make([]N.NetPacketConn, 0, 2)
	for _, host := range []string{"127.0.0.1", "127.0.0.2"} {
		address, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.DialUDP("udp4", nil, address)
		if err != nil {
			t.Fatal(err)
		}
		protocol, err := shadowaead_2022.NewWithPassword(method, serverKey+":"+userKey, nil)
		if err != nil {
			_ = conn.Close()
			t.Fatal(err)
		}
		client := protocol.DialPacketConn(conn)
		t.Cleanup(func() { _ = client.Close() })
		clients = append(clients, client)
	}
	for _, index := range []int{0, 1, 0, 1} {
		client := clients[index]
		_ = client.SetDeadline(time.Now().Add(3 * time.Second))
		payload := []byte{byte(index), 7, 9}
		if _, err := client.WriteTo(payload, echo.LocalAddr()); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, shadowaead_2022.MaxPacketSize)
		n, _, err := client.ReadFrom(reply)
		if err != nil {
			t.Fatalf("local address %d: %v", index, err)
		}
		if n != len(payload) || string(reply[:n]) != string(payload) {
			t.Fatalf("local address %d: invalid UDP reply", index)
		}
	}
}
