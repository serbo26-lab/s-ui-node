package core

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/alireza0/s-ui/database/model"
	N "github.com/sagernet/sing/common/network"
)

func countBytes(value *atomic.Int64) N.CountFunc {
	return func(n int64) { value.Add(n) }
}

// Each remote owner has a separate lock. A long-lived TCP or UDP connection
// can straddle a reset while both the controller and sampler are unavailable.
type timedUsage struct {
	mu      sync.Mutex
	history model.UsageHistory
}

func (u *timedUsage) upload(n int64)   { u.add(n, 0) }
func (u *timedUsage) download(n int64) { u.add(0, n) }

func (u *timedUsage) add(up, down int64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now().UnixNano()
	u.history = u.history.Add(model.UsageWindow{First: now, Last: now, Up: up, Down: down})
}

func (u *timedUsage) drain(rows []model.Stats, owner TrafficOwner) []model.Stats {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.history) == 0 {
		return rows
	}
	history := u.history
	u.history = nil
	row := model.Stats{Resource: "user", Tag: owner.Name, LedgerID: owner.LedgerID, UsageHistory: &history}
	var up, down int64
	for _, w := range history {
		up, down = model.AddTraffic(up, w.Up), model.AddTraffic(down, w.Down)
		row.DateTime = max(row.DateTime, w.Last/int64(time.Second))
	}
	if up > 0 {
		row.Direction, row.Traffic = true, up
		rows = append(rows, row)
		row.UsageHistory = nil
	}
	if down > 0 {
		row.Direction, row.Traffic = false, down
		rows = append(rows, row)
	}
	return rows
}
