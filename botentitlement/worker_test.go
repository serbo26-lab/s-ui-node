package botentitlement

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func TestPostCommitDeliveryFailureNeverReappliesTheGrant(t *testing.T) {
	f := nativeFixture(t)
	request := f.request(t, "postcommit")
	result := f.execute(t, request)
	expiry := f.client(t).Expiry
	calls := 0
	w := NewWorker(f.db, func(ctx context.Context, tx *gorm.DB, ids []uint) error {
		calls++
		// A separate connection must already see the committed paid effect.
		var count int64
		if err := f.db.WithContext(ctx).Model(&model.BotEntitlementEffect{}).Count(&count).Error; err != nil || count != 1 {
			t.Fatal("local I/O ran before the financial transaction committed")
		}
		if calls == 1 {
			return errors.New("synthetic sensitive backend diagnostic")
		}
		return nil
	})
	w.now = func() time.Time { return time.Unix(f.now, 0) }
	if err := w.Step(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	failed, err := f.service.Lookup(context.Background(), f.credential.Token, "customer-one", request.Command.OperationID, "")
	if err != nil || failed.State != "committed" || failed.Propagation.LocalState != "pending" || failed.Propagation.LastCode != "local_access_delivery_failed" {
		t.Fatal("delivery failure rewrote entitlement or leaked the backend diagnostic")
	}
	f.now += 2
	if err := w.Step(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	completed, err := f.service.Lookup(context.Background(), f.credential.Token, "customer-one", request.Command.OperationID, "")
	if err != nil || completed.Propagation.LocalState != "applied" || calls != 2 || f.client(t).Expiry != expiry || *completed.Effect != *result.Effect {
		t.Fatal("delivery retry changed the immutable grant")
	}
}

func TestCrashAfterCoreMutationBeforeWorkCommitSafelyRepeatsOnlyDelivery(t *testing.T) {
	f := nativeFixture(t)
	request := f.request(t, "crash")
	f.execute(t, request)
	expiry := f.client(t).Expiry
	if err := f.db.Exec(`CREATE TRIGGER reject_delivery BEFORE UPDATE OF completed ON bot_access_works WHEN NEW.completed>OLD.completed BEGIN SELECT RAISE(ABORT,'injected post-core failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	calls := 0
	w := NewWorker(f.db, func(context.Context, *gorm.DB, []uint) error { calls++; return nil })
	w.now = func() time.Time { return time.Unix(f.now, 0) }
	if err := w.Step(context.Background(), 10); err == nil || calls != 1 {
		t.Fatal("post-core commit failure was not observable")
	}
	if err := f.db.Exec("DROP TRIGGER reject_delivery").Error; err != nil {
		t.Fatal(err)
	}
	if err := w.Step(context.Background(), 10); err != nil || calls != 2 {
		t.Fatal("unfinished physical delivery was not retried")
	}
	if f.client(t).Expiry != expiry {
		t.Fatal("physical retry credited the purchased period twice")
	}
}

func TestWorkerCancellationAndMissingAdapterDoNotAcknowledgeDelivery(t *testing.T) {
	f := nativeFixture(t)
	request := f.request(t, "cancel")
	f.execute(t, request)
	w := NewWorker(f.db, nil)
	w.now = func() time.Time { return time.Unix(f.now, 0) }
	if err := w.Step(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	var work model.BotAccessWork
	if err := f.db.Take(&work).Error; err != nil || work.Completed != 0 || work.Failures != 1 {
		t.Fatal("missing core adapter acknowledged delivery")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker ignored owner lifecycle cancellation")
	}
}
