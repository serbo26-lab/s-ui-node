package trojan

import (
	"bytes"
	"context"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/listener"
	protocol "github.com/sagernet/sing-box/transport/trojan"
	"github.com/sagernet/sing/common/auth"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

func TestTransportAcceptsFragmentedTrojanKey(t *testing.T) {
	for _, split := range []int{1, 7, protocol.KeyLength - 1} {
		t.Run(strconv.Itoa(split), func(t *testing.T) { testTransportFragment(t, split) })
	}
}

func testTransportFragment(t *testing.T, split int) {
	t.Helper()
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	_ = left.SetDeadline(time.Now().Add(3 * time.Second))
	_ = right.SetDeadline(time.Now().Add(3 * time.Second))
	result := make(chan error, 1)
	service := protocol.NewService[string](adapter.NewUpstreamContextHandler(func(ctx context.Context, conn net.Conn, metadata adapter.InboundContext, _ N.CloseHandlerFunc) {
		user, valid := auth.UserFromContext[string](ctx)
		if !valid || user != "fixture" || metadata.Destination != M.ParseSocksaddr("127.0.0.1:80") {
			result <- io.ErrUnexpectedEOF
			return
		}
		payload := make([]byte, len("payload"))
		_, err := io.ReadFull(conn, payload)
		if err == nil && string(payload) != "payload" {
			err = io.ErrUnexpectedEOF
		}
		result <- err
	}, nil), nil, logger.NOP())
	if err := service.UpdateUsers([]string{"fixture"}, []string{"fixture-password"}); err != nil {
		t.Fatal(err)
	}
	h := &Inbound{logger: logger.NOP(), listener: listener.New(listener.Options{Context: t.Context()})}
	h.service.Store(&serviceSnapshot{service: service})
	packet := &packetConn{}
	if err := protocol.ClientHandshake(packet, protocol.Key("fixture-password"), M.ParseSocksaddr("127.0.0.1:80"), []byte("payload")); err != nil {
		t.Fatal(err)
	}
	request := bytes.Clone(packet.packet.Bytes())
	go func() {
		if _, err := right.Write(request[:split]); err != nil {
			result <- err
			return
		}
		_, _ = right.Write(request[split:])
	}()
	(*inboundTransportHandler)(h).NewConnectionEx(t.Context(), left, M.Socksaddr{}, M.Socksaddr{}, func(err error) { result <- err })
	if err := <-result; err != nil {
		t.Fatal("fragmented authentication was rejected", err)
	}
}

func TestTransportRejectsTruncatedTrojanKey(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	go func() { _, _ = right.Write([]byte("partial")); _ = right.Close() }()
	var rejected error
	h := &Inbound{}
	(*inboundTransportHandler)(h).NewConnectionEx(t.Context(), left, M.Socksaddr{}, M.Socksaddr{}, func(err error) { rejected = err })
	if rejected == nil {
		t.Fatal("truncated authentication reached the protocol service")
	}
}
