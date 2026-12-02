package nodes

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

func TestSlowObservationDoesNotDelayHealthyNodeOrOverlapItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		workers := newObservationWorkers(2)
		defer func() { cancel(); workers.wait.Wait() }()
		var slow, healthy atomic.Int32
		work := func(ctx context.Context, id uint) error {
			if id == 1 {
				slow.Add(1)
				<-ctx.Done()
			} else {
				healthy.Add(1)
			}
			return nil
		}
		for i := 0; i < 3; i++ {
			workers.start(ctx, []uint{1, 2}, work)
			synctest.Wait()
		}
		if slow.Load() != 1 || healthy.Load() != 3 {
			t.Fatal("slow observation blocked healthy polls or was started twice")
		}
		cancel()
		synctest.Wait()
		workers.start(ctx, []uint{1, 2}, work)
		if slow.Load() != 1 || healthy.Load() != 3 || len(workers.active) != 0 {
			t.Fatal("cancelled observations did not drain or started more work")
		}
	})
}

func TestObservationsBoundConcurrencyAndRotatePendingNodes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		workers := newObservationWorkers(2)
		defer workers.wait.Wait()
		calls := make(chan uint, 6)
		release := make(chan struct{})
		work := func(_ context.Context, id uint) error {
			calls <- id
			<-release
			return nil
		}
		workers.start(t.Context(), []uint{1, 2, 3}, work)
		synctest.Wait()
		workers.start(t.Context(), []uint{1, 2, 3}, work)
		synctest.Wait()
		if len(calls) != 2 || !workers.active[1] || !workers.active[2] {
			close(release)
			t.Fatal("observation concurrency limit was exceeded")
		}
		close(release)
		synctest.Wait()
		workers.start(t.Context(), []uint{1, 2, 3}, work)
		synctest.Wait()
		if !workers.active[3] || len(calls) != 4 {
			t.Fatal("pending node was starved by the previous batch")
		}
		workers.start(t.Context(), nil, work)
		if len(workers.active) != 0 {
			t.Fatal("finished observations were retained after nodes were removed")
		}
	})
}
