package runtime

import (
	"testing"
	"time"

	"github.com/alireza0/s-ui/antiabuse/engine"
)

func TestActivityOverlappingReportIsNotLost(t *testing.T) {
	r, c := newRuntime(t)
	f := openFlow(t, r, sourceB)
	f.Activity(3)
	now := r.stamp()
	c.advance(time.Microsecond)
	f.Activity(3)
	if got := r.observations(now); len(got) != 1 || got[0].ActivityAge == nil || *got[0].ActivityAge != 0 {
		t.Fatalf("active IP disappeared during report: %+v", got)
	}
}

func TestUsefulIPOrderThroughAdmission(t *testing.T) {
	for _, tc := range []struct {
		name            string
		sampleFirst     bool
		earlierActivity time.Duration
		firstShouldWin  bool
	}{
		{"separate polls", true, 0, true},
		{"one poll", false, 0, true},
		{"earlier second address", false, 20 * time.Second, false},
		{"expired second address", false, 70 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, clock := newRuntime(t)
			e, err := engine.New(engine.DefaultProfile())
			if err != nil {
				t.Fatal(err)
			}
			e.SetPolicies(map[string]engine.Policy{"client": {Limit: 1, Sources: []string{"node"}}})
			sample := func() engine.Result {
				now := clock.now()
				report := r.Report("node")
				e.SetSource("node", report.Snapshot.Boot)
				if err := e.Accept(report.Snapshot, now, now); err != nil {
					t.Fatal(err)
				}
				result := e.Evaluate("client", now)
				err := r.Apply(Decision{Scope: "test", Challenge: report.Challenge, Revision: report.Snapshot.Sequence, Rules: []Rule{{Client: "client", Limit: 1, Complete: result.Complete, Allowed: result.Allowed, Denied: result.Denied}}})
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			if tc.earlierActivity > 0 {
				old := openFlow(t, r, sourceA)
				old.Activity(1)
				old.Close()
				clock.advance(tc.earlierActivity)
			}
			// The earlier stream has the numerically larger address.
			first := openFlow(t, r, sourceB)
			first.Activity(1)
			if tc.sampleFirst {
				sample()
			}
			clock.advance(7 * time.Second)
			second := openFlow(t, r, sourceA)
			for i := 0; i <= 24; i++ {
				first.Activity(1)
				second.Activity(1)
				result := sample()
				if i < 24 && (!result.Checking || !first.Permit() || !second.Permit()) {
					t.Fatalf("unexpected restriction at %ds: %+v", i*5, result)
				}
				if i == 24 {
					t.Logf("earlier stream permitted=%v later stream permitted=%v", first.Permit(), second.Permit())
					if first.Permit() != tc.firstShouldWin || second.Permit() == tc.firstShouldWin {
						t.Fatalf("wrong retained address: %+v", result)
					}
				}
				clock.advance(5 * time.Second)
			}
		})
	}
}
