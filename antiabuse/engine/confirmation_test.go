package engine

import (
	"testing"
	"time"
)

// A controller tick and each peer response trigger separate evaluations.
// The first evaluation of the confirmation period may still contain the
// preceding observation of one of the two addresses.
func TestConfirmationWithIndependentPolls(t *testing.T) {
	for _, tc := range []struct {
		name        string
		window      time.Duration
		remoteFirst bool
	}{
		{"local first", 32 * time.Second, false},
		{"node first", 32 * time.Second, true},
		{"confirmation covers the transition", 30 * time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEngine(t, 1, "local", "node")
			e.profile.Activity = 20 * time.Second
			e.profile.Transition = tc.window
			if err := e.profile.Validate(); err != nil {
				t.Fatal(err)
			}
			accept(t, e, "local", 1, start, active(addressA))
			accept(t, e, "node", 1, start)
			e.Evaluate("client", start)
			overlap := start.Add(time.Second)
			accept(t, e, "local", 2, overlap, active(addressA))
			accept(t, e, "node", 2, overlap, active(addressB))
			e.Evaluate("client", overlap)
			for i := 1; i <= 7; i++ {
				elapsed := time.Duration(i) * 5 * time.Second
				now := overlap.Add(elapsed)
				local := func() { accept(t, e, "local", uint64(i+2), now, active(addressA)) }
				remote := func() { accept(t, e, "node", uint64(i+2), now, active(addressB)) }
				first, second := local, remote
				if tc.remoteFirst {
					first, second = second, first
				}
				first()
				e.Evaluate("client", now)
				second()
				result := e.Evaluate("client", now)
				checkPollDecision(t, result, elapsed, tc.window)
			}
		})
	}
}

func checkPollDecision(t *testing.T, result Result, elapsed, window time.Duration) {
	t.Helper()
	if !result.Complete || result.Active != 2 || !contains(result.Allowed, addressA) {
		t.Fatalf("incumbent or observation lost after %v: %+v", elapsed, result)
	}
	if elapsed < window {
		if !result.Checking || len(result.Denied) != 0 {
			t.Fatal("restricted during transition")
		}
	} else if result.Checking || !contains(result.Denied, addressB) {
		t.Fatalf("sustained excess not confirmed after %v: %+v", elapsed, result)
	}
}

func TestConfirmationNeedsAnotherUsefulObservation(t *testing.T) {
	e := newEngine(t, 1, "local", "node")
	accept(t, e, "local", 1, start, active(addressA))
	accept(t, e, "node", 1, start, active(addressB))
	e.Evaluate("client", start)
	at := start.Add(90 * time.Second)
	accept(t, e, "local", 2, at, active(addressA))
	accept(t, e, "node", 2, at, attempt(addressB))
	e.Evaluate("client", at)
	at = start.Add(120 * time.Second)
	accept(t, e, "local", 3, at, active(addressA))
	accept(t, e, "node", 3, at, active(addressB))
	if result := e.Evaluate("client", at); !result.Checking || len(result.Denied) != 0 {
		t.Fatal("one new observation or a retry confirmed excess")
	}
	at = at.Add(time.Second)
	cached := active(addressB)
	cached.ActivityAge = age(time.Second)
	accept(t, e, "node", 4, at, cached)
	if result := e.Evaluate("client", at); !result.Checking || len(result.Denied) != 0 {
		t.Fatal("a cached report confirmed excess")
	}
	at = at.Add(time.Second)
	accept(t, e, "node", 5, at, active(addressB))
	if result := e.Evaluate("client", at); result.Checking || !contains(result.Denied, addressB) {
		t.Fatal("fresh traffic failed to confirm excess")
	}
}

func TestUsefulTrafficKeepsPriorityOverOldAttempts(t *testing.T) {
	e := newEngine(t, 1, "local")
	accept(t, e, "local", 1, start, attempt(addressA))
	e.Evaluate("client", start)
	at := start.Add(time.Second)
	accept(t, e, "local", 2, at, attempt(addressA), active(addressB), active(addressC))
	result := e.Evaluate("client", at)
	if result.Active != 2 || !contains(result.Allowed, addressB) || !contains(result.Allowed, addressC) || !contains(result.Denied, addressA) {
		t.Fatalf("retry displaced an active address: %+v", result)
	}
}
