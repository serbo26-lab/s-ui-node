package nodes

import (
	"context"
	"sync"
)

// Only the observation loop owns active and next. Workers report completion
// through the bounded channel so a slow node does not hold the whole batch.
type observationWorkers struct {
	active    map[uint]bool
	completed chan uint
	wait      sync.WaitGroup
	next      int
}

func newObservationWorkers(parallel int) *observationWorkers {
	return &observationWorkers{active: map[uint]bool{}, completed: make(chan uint, parallel)}
}

func (w *observationWorkers) collect() {
	for {
		select {
		case id := <-w.completed:
			delete(w.active, id)
		default:
			return
		}
	}
}

func (w *observationWorkers) start(ctx context.Context, ids []uint, work func(context.Context, uint) error) {
	w.collect()
	if len(ids) == 0 {
		return
	}
	w.next %= len(ids)
	for range ids {
		if ctx.Err() != nil || len(w.active) == cap(w.completed) {
			return
		}
		id := ids[w.next]
		w.next = (w.next + 1) % len(ids)
		if w.active[id] || jobRunning(id) {
			continue
		}
		w.active[id] = true
		w.wait.Add(1)
		go func() {
			defer w.wait.Done()
			_ = work(ctx, id)
			w.completed <- id
		}()
	}
}
