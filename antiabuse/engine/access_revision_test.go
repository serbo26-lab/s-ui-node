package engine

import (
	"testing"
	"time"
)

func suspendPoll(t *testing.T, e *Engine, seq uint64, at time.Time) {
	t.Helper()
	e.RemoveSource("local")
	if r := e.Evaluate("client", at); r.Complete || r.Checking || len(r.Allowed)+len(r.Denied) != 0 {
		t.Fatal("missing source authorized a decision", r)
	}
	e.SetSource("local", "boot")
	old := Snapshot{Source: "local", Boot: "boot", Sequence: seq, Complete: true}
	if err := e.Accept(old, at, at); err == nil {
		t.Fatal("replayed sequence after a missing poll")
	}
}

func TestRepeatedBriefPollGapsDoNotRestartTransition(t *testing.T) {
	e := newEngine(t, 1, "local")
	accept(t, e, "local", 1, start, active(addressB))
	e.Evaluate("client", start)
	for i := 0; i <= 25; i++ {
		at := start.Add(time.Duration(1+5*i) * time.Second)
		seq := uint64(i + 2)
		if i%6 == 0 || i == 25 {
			suspendPoll(t, e, seq-1, at)
		}
		accept(t, e, "local", seq, at, active(addressA), active(addressB))
		r := e.Evaluate("client", at)
		if i < 24 && (!r.Checking || len(r.Denied) != 0) {
			t.Fatal("premature decision", i, r)
		}
		if i >= 24 && (!contains(r.Denied, addressA) || !contains(r.Allowed, addressB)) {
			t.Fatal("lost deadline or earlier address", i, r)
		}
	}
}

func TestRestrictionRequiresFreshCoverageAfterInterruption(t *testing.T) {
	for _, reason := range []string{"timeout", "new boot", "incomplete"} {
		t.Run(reason, func(t *testing.T) {
			e := newEngine(t, 1, "local")
			at := restrictPair(t, e)
			suspendPoll(t, e, 4, at)
			boot := "boot"
			switch reason {
			case "timeout":
				at = at.Add(14 * time.Second) // exactly 15 s since the last complete report
			case "new boot":
				boot = "new"
				e.SetSource("local", boot)
			case "incomplete":
				partial := Snapshot{Source: "local", Boot: boot, Sequence: 5, Complete: true, IncompleteClients: []string{"client"}}
				if err := e.Accept(partial, at, at); err != nil {
					t.Fatal(err)
				}
				e.Evaluate("client", at)
			}
			current := Snapshot{Source: "local", Boot: boot, Sequence: 6, Complete: true,
				Entries: []Observation{active(addressA), active(addressB)}}
			if err := e.Accept(current, at, at); err != nil {
				t.Fatal(err)
			}
			if r := e.Evaluate("client", at); !r.Checking || len(r.Denied) > 0 {
				t.Fatal("stale restriction resumed", r)
			}
		})
	}
}

func TestRemovingLastPolicyPrunesSourceWatermark(t *testing.T) {
	e := newEngine(t, 1, "local")
	accept(t, e, "local", 1, start, active(addressA))
	e.RemoveSource("local")
	e.SetPolicies(nil)
	if len(e.sources) != 0 {
		t.Fatal("removed source left a watermark")
	}
}
