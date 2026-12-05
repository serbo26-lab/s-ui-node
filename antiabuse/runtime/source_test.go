package runtime

import (
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alireza0/s-ui/antiabuse/engine"
)

func TestProxyPolicyChangeDoesNotReusePriorSourceObservations(t *testing.T) {
	r, clock := newRuntime(t)
	flow := openFlow(t, r, sourceA)
	flow.Activity(1)
	clock.advance(time.Second)
	if err := r.SetTrustedProxies([]netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}); err != nil {
		t.Fatal(err)
	}
	if len(r.Report("local").Snapshot.Entries) != 0 {
		t.Fatal("prior source definition survived a trust policy change")
	}
	flow.Activity(1)
	if len(r.Report("local").Snapshot.Entries) != 1 {
		t.Fatal("new useful traffic was not observed")
	}
}

func TestSourcePolicyIsCopiedAndReloaded(t *testing.T) {
	r, err := New(engine.DefaultProfile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer, client := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("198.51.100.1")
	proxies := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	if err := r.SetTrustedProxies(proxies); err != nil {
		t.Fatal(err)
	}
	proxies[0] = netip.MustParsePrefix("203.0.113.0/24")
	if got := r.ForwardedSource(peer, []string{client.String()}); got != client {
		t.Fatal("caller changed source policy", got)
	}
	if err := r.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	if got := r.ForwardedSource(peer, []string{client.String()}); got != peer {
		t.Fatal("removed trust remained active", got)
	}
}

func TestSourcePolicyChangeDiscardsInFlightObservations(t *testing.T) {
	for _, operation := range []string{"activity", "attempt"} {
		t.Run(operation, func(t *testing.T) {
			testSourcePolicyChangeDiscardsInFlightObservations(t, operation)
		})
	}
}

func testSourcePolicyChangeDiscardsInFlightObservations(t *testing.T, operation string) {
	t.Helper()
	r, clock := newRuntime(t)
	if err := r.SetTrustedProxies([]netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}); err != nil {
		t.Fatal(err)
	}
	resolved, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var block atomic.Bool
	flow, err := r.Open(Identity{Inbound: "in", User: "user"}, func() netip.Addr {
		address := r.ForwardedSource(sourceA, []string{"198.51.100.1"})
		if block.CompareAndSwap(true, false) {
			close(resolved)
			<-resume
		}
		return address
	})
	if err != nil {
		t.Fatal(err)
	}
	defer flow.Close()
	block.Store(true)
	go func() {
		defer close(done)
		if operation == "activity" {
			flow.Activity(1)
		} else {
			flow.Permit()
		}
	}()
	<-resolved
	clock.advance(time.Second)
	err = r.SetTrustedProxies(nil)
	close(resume)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	if state := r.Report("local").Snapshot; len(state.Entries) != 0 {
		t.Fatal("an in-flight observation reused the prior source policy", state)
	}
	flow.Activity(1)
	state := r.Report("local").Snapshot
	if len(state.Entries) != 1 || state.Entries[0].Address != sourceA || state.Entries[0].ActivityAge == nil {
		t.Fatal("traffic under the current source policy was not observed", state)
	}
}
