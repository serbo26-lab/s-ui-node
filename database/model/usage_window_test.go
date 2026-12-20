package model

import (
	"testing"
	"time"
)

func TestUsageHistoryPreservesUTCAlignedPeriodsAndTotals(t *testing.T) {
	start := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, step := range []time.Duration{time.Microsecond, time.Second, time.Minute, time.Hour, 24 * time.Hour} {
		var h UsageHistory
		const count = 4 * MaxUsageWindows
		for i := range count {
			stamp := start.Add(time.Duration(i-count/2) * step).UnixNano()
			h = h.Add(UsageWindow{First: stamp, Last: stamp, Up: 1, Down: 3})
		}
		var up, down, before int64
		for _, w := range h {
			up += w.Up
			down += w.Down
			if w.Last < start.UnixNano() {
				before += w.Up
			}
		}
		if len(h) > MaxUsageWindows || up != count || down != 3*count || step < 24*time.Hour && before != count/2 {
			t.Fatalf("step=%s windows=%d total=%d/%d before=%d", step, len(h), up, down, before)
		}
	}
}
