package nodes

import (
	"context"
	"sync"
)

var controlRuntime = struct {
	sync.Mutex
	pool       *controlPool
	factory    func() *controlPool
	paused     uint
	generation uint64
}{factory: func() *controlPool { return newControlPool(context.Background(), connectSSH) }}

func currentControlPool() (*controlPool, error) {
	controlRuntime.Lock()
	defer controlRuntime.Unlock()
	if controlRuntime.paused != 0 {
		return nil, errControlStopped
	}
	if controlRuntime.pool == nil {
		controlRuntime.pool = controlRuntime.factory()
	}
	return controlRuntime.pool, nil
}

func startControlConnections(parent context.Context) func() {
	controlRuntime.Lock()
	old := controlRuntime.pool
	controlRuntime.generation++
	generation := controlRuntime.generation
	controlRuntime.pool = nil
	controlRuntime.factory = func() *controlPool { return newControlPool(parent, connectSSH) }
	controlRuntime.Unlock()
	if old != nil {
		old.close()
	}
	return func() {
		controlRuntime.Lock()
		if controlRuntime.generation != generation {
			controlRuntime.Unlock()
			return
		}
		pool := controlRuntime.pool
		controlRuntime.pool = nil
		controlRuntime.factory = func() *controlPool { return &controlPool{closed: true} }
		controlRuntime.Unlock()
		if pool != nil {
			pool.close()
		}
	}
}

func invalidateNodeControl(id uint) {
	controlRuntime.Lock()
	pool := controlRuntime.pool
	controlRuntime.Unlock()
	if pool != nil {
		pool.invalidate(id)
	}
}

// SuspendControlConnections closes every generation before the database/key
// pair is replaced. No old policy exchange may reconnect until import finishes.
func SuspendControlConnections() func() {
	controlRuntime.Lock()
	controlRuntime.paused++
	pool := controlRuntime.pool
	controlRuntime.pool = nil
	controlRuntime.Unlock()
	if pool != nil {
		pool.close()
	}
	var once sync.Once
	return func() { once.Do(func() { controlRuntime.Lock(); controlRuntime.paused--; controlRuntime.Unlock() }) }
}
