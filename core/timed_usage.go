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

// Each metered owner has a separate lock. A long-lived TCP or UDP connection
// can straddle a reset while both the controller and sampler are unavailable.
type timedUsage struct {
	mu      sync.Mutex
	history model.UsageHistory
	pending map[int64]int
}

func (u *timedUsage) upload(n int64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now().UnixNano()
	u.history = u.history.Add(model.UsageWindow{First: now, Last: now, Up: n})
}

func (u *timedUsage) beginWrite() int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.pending == nil {
		u.pending = make(map[int64]int)
	}
	started := time.Now().UnixNano()
	u.pending[started]++
	return started
}

func (u *timedUsage) endWrite(started, n int64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.pending[started]--; u.pending[started] == 0 {
		delete(u.pending, started)
	}
	if n > 0 {
		u.history = u.history.Add(model.UsageWindow{First: started, Last: started, Down: n})
	}
}

func (u *timedUsage) drain(rows []model.Stats, owner TrafficOwner, pending map[string]int64) []model.Stats {
	u.mu.Lock()
	defer u.mu.Unlock()
	if pending != nil {
		for at := range u.pending {
			if old := pending[owner.LedgerID]; old == 0 || at < old {
				pending[owner.LedgerID] = at
			}
		}
	}
	if len(u.history) == 0 {
		return rows
	}
	history := u.history
	u.history = nil
	row := model.Stats{Resource: "user", Tag: owner.Name, OwnerID: owner.ID, OwnerCreated: owner.CreatedAt, LedgerID: owner.LedgerID, UsageHistory: &history}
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
