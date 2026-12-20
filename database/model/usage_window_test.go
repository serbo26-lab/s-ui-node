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

func TestUsageHistoryRetainsBriefPauseBetweenDenseBursts(t *testing.T) {
	// 50s of traffic with a 2ms idle gap around a manual reset.
	boundary := time.Date(2030, 1, 1, 0, 0, 45, 43123000, time.UTC).UnixNano()
	var h UsageHistory
	for i := -450000; i < 50000; i++ {
		at := boundary + int64(i)*100000
		if i < 0 {
			at -= 1e6
		} else {
			at += 1e6
		}
		h = h.Add(UsageWindow{First: at, Last: at, Up: 1})
	}
	var old, current int64
	for _, w := range h {
		if w.Last < boundary {
			old += w.Up
		}
		if w.First >= boundary {
			current += w.Up
		}
	}
	if old != 450000 || current != 50000 {
		t.Fatalf("periods merged despite a pause, old=%d current=%d", old, current)
	}
}
