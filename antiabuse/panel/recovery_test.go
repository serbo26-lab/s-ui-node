package panel

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestRecoverConcurrentNotify(t *testing.T) {
	c, r, now := localController(t)
	ctx := context.Background()
	f := nativeFlow(t, r, "192.0.2.1")
	f.Activity(1)
	c.tick(ctx)
	// Same policy and bindings, second save emits a notification while reading the plan.
	q := c.store.db.Callback().Query()
	if err := q.After("gorm:query").Register("test:notify", func(tx *gorm.DB) { c.Notify() }); err != nil {
		t.Fatal(err)
	}
	c.tick(ctx)
	if err := q.Remove("test:notify"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		*now = now.Add(5 * time.Second)
		f.Activity(3)
		c.tick(ctx)
	}
	row := c.Status([]uint{1}).Clients[0]
	if !row.Available || row.ActiveCount == nil || *row.ActiveCount != 1 || !row.Applied {
		t.Errorf("control failed to recover: active=%v available=%v applied=%v", activeCountOrMissing(row.ActiveCount), row.Available, row.Applied)
	}
}

func activeCountOrMissing(count *int) int {
	if count == nil {
		return -1
	}
	return *count
}

func TestDeniedExpiresAndIdleSlotIsReleased(t *testing.T) {
	c, r, now := localController(t)
	ctx := context.Background()
	a := nativeFlow(t, r, "192.0.2.1")
	a.Activity(1)
	c.tick(ctx)
	*now = now.Add(time.Second)
	b := nativeFlow(t, r, "192.0.2.2")
	b.Activity(1)
	c.tick(ctx)
	for i := 0; i < 24; i++ {
		*now = now.Add(5 * time.Second)
		a.Activity(1)
		b.Activity(1)
		c.tick(ctx)
	}
	row := c.Status([]uint{1}).Clients[0]
	if b.Permit() || row.Denied != 1 || !row.Applied {
		t.Fatal("precondition not met: no confirmed denial")
	}
	*now = now.Add(15 * time.Second)
	expired := c.Status([]uint{1}).Clients[0]
	if expired.Denied != 0 {
		t.Errorf("stale view still advertises %d denied, available=%v, applied=%v", expired.Denied, expired.Available, expired.Applied)
	}
	c.tick(ctx)
	// Authorised A only checks its permission, B retries. There is no payload from A for >2 windows.
	for i := 0; i < 26; i++ {
		*now = now.Add(5 * time.Second)
		a.Permit()
		b.Permit()
		c.tick(ctx)
	}
	if !b.Permit() {
		row := c.Status([]uint{1}).Clients[0]
		t.Errorf("idle A holds a slot indefinitely despite no payload: active=%d denied=%d", activeCountOrMissing(row.ActiveCount), row.Denied)
	}
}
