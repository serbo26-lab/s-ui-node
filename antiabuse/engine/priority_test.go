package engine

import (
	"testing"
	"time"
)

func TestLowerLimitRetainsEarlierUsefulAddress(t *testing.T) {
	e := newEngine(t, 2, "node")
	accept(t, e, "node", 1, start, active(addressB))
	e.Evaluate("client", start)
	overlap := start.Add(7 * time.Second)
	accept(t, e, "node", 2, overlap, active(addressA), active(addressB))
	e.Evaluate("client", overlap)
	e.SetPolicies(map[string]Policy{"client": {Limit: 1, Sources: []string{"node"}}})
	if r := e.Evaluate("client", overlap); !r.Checking || len(r.Denied) != 0 {
		t.Fatal("no transition after reduction", r)
	}
	for i := 1; i <= 24; i++ {
		at := overlap.Add(time.Duration(i) * 5 * time.Second)
		accept(t, e, "node", uint64(2+i), at, active(addressA), active(addressB))
		r := e.Evaluate("client", at)
		if i == 24 && (!contains(r.Allowed, addressB) || !contains(r.Denied, addressA)) {
			t.Fatalf("older address lost after a limit reduction: %+v", r)
		}
	}
}

func TestIPPriorityTieAndNoAttemptSeniority(t *testing.T) {
	for _, tc := range []struct {
		name   string
		firstB time.Duration
		keepB  bool
	}{
		{"same instant", 0, false},
		{"useful before retry", time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEngine(t, 1, "node")
			accept(t, e, "node", 1, start, attempt(addressA))
			e.Evaluate("client", start)
			for i := 0; i <= 24; i++ {
				at := start.Add(7*time.Second + time.Duration(i)*5*time.Second)
				a, b := active(addressA), active(addressB)
				a.FirstActivityAge = age(time.Duration(i) * 5 * time.Second)
				b.FirstActivityAge = age(*a.FirstActivityAge + tc.firstB)
				accept(t, e, "node", uint64(2+i), at, b, a)
				got := e.Evaluate("client", at)
				if i == 24 && (contains(got.Allowed, addressB) != tc.keepB || contains(got.Denied, addressA) != tc.keepB) {
					t.Fatalf("unresolved tie or retry took priority: %+v", got)
				}
			}
		})
	}
}
