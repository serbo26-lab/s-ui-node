package botentitlement

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func TestRenewalEnablesReviewedAccessAndDefersUnknownDisabledAccess(t *testing.T) {
	for _, reviewed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unreviewed", true: "reviewed"}[reviewed], func(t *testing.T) {
			f := nativeFixture(t)
			if err := f.db.Model(&model.Client{}).Where("id=1").Update("enable", false).Error; err != nil {
				t.Fatal(err)
			}
			if reviewed {
				f.control(t, "review", ControlTerms{})
			}
			before := f.client(t)
			result := f.execute(t, f.request(t, "renew"))
			if result.State != "committed" || result.Effect.After.Enabled != reviewed || result.Effect.After.ActivationDue == reviewed || f.client(t).Expiry != before.Expiry+30*86400 {
				t.Fatal("paid renewal lost credit or guessed unreviewed restriction state")
			}
			if !reviewed {
				finishUnknownReview(t, f)
			}
		})
	}
}

func TestUnknownNativeAccessCannotBecomeUnlimitedInContextOrRenewal(t *testing.T) {
	for _, field := range []string{"volume", "expiry"} {
		t.Run(field, func(t *testing.T) {
			f := nativeFixture(t)
			// Column names are from this fixed test list, never request input.
			if err := f.db.Model(&model.Client{}).Where("id=1").Update(field, nil).Error; err != nil {
				t.Fatal(err)
			}
			if _, err := f.service.Context(context.Background(), f.credential.Token, "customer-one", f.binding.ID); !errors.Is(err, botintegration.ErrProjection) {
				t.Fatal("unknown native access was projected as unlimited")
			}
			request := f.request(t, "unknown-access")
			if _, err := f.service.Execute(context.Background(), f.credential.Token, request); !errors.Is(err, botintegration.ErrProjection) {
				t.Fatal("renewal fabricated known zero from NULL native access")
			}
		})
	}
}

func finishUnknownReview(t *testing.T, f *fixture) {
	t.Helper()
	if err := f.db.Model(&model.Client{}).Where("id=1").Update("enable", true).Error; err != nil {
		t.Fatal(err)
	}
	if f.client(t).Enable {
		t.Fatal("ordinary native update bypassed unknown restriction review")
	}
	f.control(t, "clear", ControlTerms{})
	if !f.client(t).Enable {
		t.Fatal("explicit review did not deliver the already credited activation")
	}
}

func TestNativeAutomaticResetCannotBypassAnActiveRestriction(t *testing.T) {
	f := nativeFixture(t)
	f.control(t, "block", ControlTerms{Blocked: true, Reason: "antiabuse"})
	request := f.request(t, "paid-under-hold")
	reset := int64(30)
	request.Command.Renew.AutoReset = true
	request.Command.Renew.ResetDays = &reset
	request.Command.Renew.TrafficAction = "restart_cycle"
	before := f.client(t)
	result := f.execute(t, request)
	after := f.client(t)
	if result.State != "committed" || after.Enable || !result.Effect.After.Restricted || !result.Effect.After.ActivationDue {
		t.Fatal("payment bypassed the native hold or lost deferred activation")
	}
	if after.Up != 0 || after.Down != 0 || after.TotalUp != before.TotalUp+before.Up || after.TotalDown != before.TotalDown+before.Down || after.NextReset != f.now+30*86400 {
		t.Fatal("explicit restart-cycle counters or future reset boundary differ")
	}
	if err := f.db.Model(&model.Client{}).Where("id=1").Updates(map[string]any{"enable": true, "up": 0, "down": 0}).Error; err != nil {
		t.Fatal(err)
	}
	if f.client(t).Enable {
		t.Fatal("native reset re-enabled an actively restricted subscription")
	}
	f.control(t, "clear", ControlTerms{})
	if !f.client(t).Enable {
		t.Fatal("clearing reviewed restriction lost deferred activation")
	}
}

func TestFiniteRestrictionExpiresWithoutReapplyingThePaidPeriod(t *testing.T) {
	f := nativeFixture(t)
	until := f.now + 60
	f.control(t, "temporary-block", ControlTerms{Blocked: true, BlockedUntil: &until, Reason: "operator"})
	f.execute(t, f.request(t, "paid"))
	expiry := f.client(t).Expiry
	f.now = until + 1
	w := NewWorker(f.db, func(context.Context, *gorm.DB, []uint) error { return nil })
	w.now = func() time.Time { return time.Unix(f.now, 0) }
	if err := w.Step(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	if !f.client(t).Enable || f.client(t).Expiry != expiry {
		t.Fatal("restriction expiry failed to restore owed access or credited the period twice")
	}
	var policy model.BotAccessControl
	if err := f.db.Where("subscription_id=?", f.binding.ID).Take(&policy).Error; err != nil || policy.Blocked || policy.ActivationDue {
		t.Fatal("expired restriction was not durably cleared")
	}
}

func TestExplicitRestartRejectsUnknownCountersInsteadOfFabricatingZero(t *testing.T) {
	f := nativeFixture(t)
	if err := f.db.Exec("UPDATE clients SET up=NULL WHERE id=1").Error; err != nil {
		t.Fatal(err)
	}
	request := f.request(t, "unknown-counters")
	days := int64(7)
	request.Command.Renew.AutoReset = true
	request.Command.Renew.ResetDays = &days
	request.Command.Renew.TrafficAction = "restart_cycle"
	result := f.execute(t, request)
	if result.Attempt.State != "rejected" || result.Attempt.Code != "traffic_counters_unavailable" || result.Effect != nil {
		t.Fatal("NULL traffic became a known zero during paid application")
	}
}
