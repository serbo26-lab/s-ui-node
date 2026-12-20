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

type admissionCase struct {
	name            string
	sampleFirst     bool
	earlierActivity time.Duration
	firstShouldWin  bool
}

func TestUsefulIPOrderThroughAdmission(t *testing.T) {
	for _, tc := range []admissionCase{
		{"separate polls", true, 0, true},
		{"one poll", false, 0, true},
		{"earlier second address", false, 20 * time.Second, false},
		{"expired second address", false, 70 * time.Second, true},
	} {
		t.Run(tc.name, tc.check)
	}
}

func (tc admissionCase) check(t *testing.T) {
	r, clock := newRuntime(t)
	e, err := engine.New(engine.DefaultProfile())
	if err != nil {
		t.Fatal(err)
	}
	e.SetPolicies(map[string]engine.Policy{"client": {Limit: 1, Sources: []string{"node"}}})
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
		sampleAdmission(t, r, e, clock.now())
	}
	clock.advance(7 * time.Second)
	second := openFlow(t, r, sourceA)
	for elapsed := time.Duration(0); elapsed < 2*time.Minute; elapsed += 5 * time.Second {
		first.Activity(1)
		second.Activity(1)
		result := sampleAdmission(t, r, e, clock.now())
		if !result.Checking || !first.Permit() || !second.Permit() {
			t.Fatalf("unexpected restriction at %v: %+v", elapsed, result)
		}
		clock.advance(5 * time.Second)
	}
	first.Activity(1)
	second.Activity(1)
	result := sampleAdmission(t, r, e, clock.now())
	earlier, later := first.Permit(), second.Permit()
	t.Logf("earlier stream permitted=%v later stream permitted=%v", earlier, later)
	if result.Checking || len(result.Denied) != 1 || earlier != tc.firstShouldWin || later == tc.firstShouldWin {
		t.Fatalf("wrong retained address: %+v", result)
	}
}

func sampleAdmission(t *testing.T, r *Runtime, e *engine.Engine, now time.Time) engine.Result {
	t.Helper()
	report := r.Report("node")
	e.SetSource("node", report.Snapshot.Boot)
	if err := e.Accept(report.Snapshot, now, now); err != nil {
		t.Fatal(err)
	}
	result := e.Evaluate("client", now)
	rule := Rule{Client: "client", Limit: 1, Complete: result.Complete, Allowed: result.Allowed, Denied: result.Denied}
	err := r.Apply(Decision{Scope: "test", Challenge: report.Challenge, Revision: report.Snapshot.Sequence, Rules: []Rule{rule}})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
