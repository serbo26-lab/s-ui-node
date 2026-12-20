package model

import "time"

// UsageWindow records actual transfer times, not the time a collector drains
// the tracker. Timestamps are inclusive Unix nanoseconds. Remote accounting
// alone uses these transient counters and the agent's private checkpoint.
type UsageWindow struct {
	First int64 `json:"f"`
	Last  int64 `json:"l"`
	Up    int64 `json:"u"`
	Down  int64 `json:"d"`
}

const MaxUsageWindows = 8192

type UsageHistory []UsageWindow

func (h UsageHistory) Add(w UsageWindow) UsageHistory {
	if len(h) >= MaxUsageWindows {
		h = compactUsage(h)
	}
	return append(h, w)
}

// Retain exact recent events. Under load coalesce the older part, starting
// with adjacent events in the same UTC time bucket, from microseconds to minutes,
// hour and day. Sparse transfers on opposite sides of a gap stay separate.
// In particular an aligned midnight is preserved even during a long outage.
func compactUsage(h UsageHistory) UsageHistory {
	const target = MaxUsageWindows * 3 / 4
	for _, width := range [...]time.Duration{time.Microsecond, 10 * time.Microsecond, 100 * time.Microsecond, time.Millisecond, 10 * time.Millisecond,
		100 * time.Millisecond, time.Second, 10 * time.Second, time.Minute, 10 * time.Minute, time.Hour, 24 * time.Hour} {
		h = mergeUsage(h, int64(width), target)
		if len(h) <= target {
			return h
		}
	}
	// Even the daily buckets overflowed. Keep totals even beyond retention.
	return mergeUsage(h, 0, target)
}

func mergeUsage(h UsageHistory, width int64, target int) UsageHistory {
	out := h[:1]
	for i, w := range h[1:] {
		prev := &out[len(out)-1]
		if width == 0 || (min(prev.First, w.First)/width == max(prev.Last, w.Last)/width) {
			prev.First, prev.Last = min(prev.First, w.First), max(prev.Last, w.Last)
			prev.Up, prev.Down = AddTraffic(prev.Up, w.Up), AddTraffic(prev.Down, w.Down)
		} else {
			out = append(out, w)
		}
		if len(out)+len(h)-i-2 <= target {
			return append(out, h[i+2:]...)
		}
	}
	return out
}
