package service

import (
	"slices"
	"time"

	"github.com/alireza0/s-ui/database/model"
)

// The statistics writer and the reset job can reach the same boundary in
// either order. Roll the counters once. Only the job changes the schedule
// and permissions. A later manual reset also supersedes an overdue boundary.
func rollUsageTo(c *model.Client, start int64) bool {
	if start <= c.UsageStartNS {
		return false
	}
	c.UsageStartNS = start
	c.TotalUp = model.AddTraffic(c.TotalUp, c.Up)
	c.TotalDown = model.AddTraffic(c.TotalDown, c.Down)
	c.Up, c.Down = 0, 0
	return true
}

// A drain carries both directions' timing on just its first user row. Two
// drains can put that history on different rows. Never mutate the input on
// aggregation: a rolled-back SQL transaction will hand us those rows again.
func mergeUsageHistory(a, b *model.UsageHistory) *model.UsageHistory {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	combined := slices.Clone(*a)
	for _, window := range *b {
		combined = combined.Add(window)
	}
	return &combined
}

func (usage clientUsage) localCharges(c model.Client, now int64, update map[string]any) bool {
	if usageDue(&c, now) {
		if rollUsageTo(&c, scheduledUsageStart(&c, now)) {
			update["usage_start_ns"] = c.UsageStartNS
		}
	}
	var history model.UsageHistory
	if usage.history != nil {
		history = *usage.history
	}
	var pastUp, pastDown int64
	var uncertain bool
	if c.UsageStartNS > 0 {
		pastUp, pastDown, uncertain = history.Closed(c.UsageStartNS, usage.up, usage.down)
	}
	update["up"] = model.AddTraffic(c.Up, usage.up-pastUp)
	update["down"] = model.AddTraffic(c.Down, usage.down-pastDown)
	if pastUp > 0 || pastDown > 0 || update["usage_start_ns"] != nil {
		update["total_up"] = model.AddTraffic(c.TotalUp, pastUp)
		update["total_down"] = model.AddTraffic(c.TotalDown, pastDown)
	}
	return uncertain
}

func usageDue(c *model.Client, now int64) bool {
	return c.AutoReset && !c.DelayStart && c.ResetDays > 0 && c.NextReset > 0 && c.NextReset <= now
}

func usageCycleOpen(c *model.Client, now int64) bool {
	return usageDue(c, now) && c.UsageStartNS >= scheduledUsageStart(c, now)
}

// A renewal can advance the date before the periodic job runs. Only the
// stored schedule determines the boundary for delayed local and remote data.
// A later manual reset, or a drain that opened this period, already won.
func advanceUsageSchedule(dst, stored *model.Client, due int64) bool {
	now := time.Now().Unix()
	if due != stored.NextReset || !usageDue(stored, now) || !dst.AutoReset || dst.DelayStart || dst.ResetDays <= 0 || dst.NextReset <= now {
		return false
	}
	rollUsageTo(stored, scheduledUsageStart(stored, now))
	dst.PreserveTraffic = true
	return true
}
