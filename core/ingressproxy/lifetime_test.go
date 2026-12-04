package ingressproxy

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestPrivateForwardingSocketClosesWithItsOwningContext(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	ctx, cancel := context.WithCancel(t.Context())
	conn := connectionLifetime(ctx, left)
	defer conn.Close()
	done := make(chan error, 1)
	go func() { _, err := right.Read(make([]byte, 1)); done <- err }()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("retired forwarding socket remained readable")
		}
	case <-time.After(time.Second):
		t.Fatal("runtime cancellation left a private fallback socket open")
	}
}
