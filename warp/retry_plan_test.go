package warp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database/model"
)

func TestStaleRetryAfterLostResponse(t *testing.T) {
	db := testStore(t)
	client := assigned(t, db, 1)
	requireOK(t, db.Create(&ipmodel.ClientRule{ClientID: client.Id, CreatedAt: client.CreatedAt, Limit: 1}).Error)
	attempt := func(outcome error) {
		t.Helper()
		_, err := step(t.Context(), db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
			c.PrivateKey = "fixture"
			requireOK(t, save(c))
			return c, outcome
		})
		requireOK(t, err)
		if drain(t, db, 0) != 0 {
			t.Fatal("automatic resubmission")
		}
	}
	// Both tabs see a rejection. One tab tries again and loses the reply.
	attempt(ErrRegistrationRejected)
	rejected, err := ReadStatus(db, client.Id)
	requireOK(t, err)
	known := browserPlan(t, rejected)
	requireOK(t, RetryIfCurrent(db, client.Id, 1, known))
	attempt(errors.New("simulated lost response"))
	s, err := ReadStatus(db, client.Id)
	requireOK(t, err)
	checkUncertainStatus(t, s, true)
	if err := RetryIfCurrent(db, client.Id, 1, known); !errors.Is(err, ErrRetryChanged) {
		t.Fatal("an old button authorized an unconfirmed POST")
	}
	if drain(t, db, 0) != 0 {
		t.Fatal("stale confirmation queued another device")
	}
	confirmed := browserPlan(t, s)
	requireOK(t, RetryIfCurrent(db, client.Id, 1, confirmed))
	if err := RetryIfCurrent(db, client.Id, 1, confirmed); err == nil {
		t.Fatal("a second request was accepted while busy")
	}
	if drain(t, db, 0) != 1 {
		t.Fatal("expected one explicitly confirmed retry")
	}
	if err := RetryIfCurrent(db, client.Id, 1, confirmed); !errors.Is(err, ErrRetryChanged) {
		t.Fatal("an already completed retry was accepted")
	}
}

func TestRetryPlanMatchesOnlyCurrentOwnerAndProfile(t *testing.T) {
	db := testStore(t)
	client := assigned(t, db, 1, 2)
	requireOK(t, db.Model(&model.WarpAssignment{}).Where("client_id = ?", client.Id).Update("cursor", 0).Error)
	for _, item := range []struct {
		profile, number uint
		owner           int64
	}{
		{1, 3, client.CreatedAt}, {1, 1, client.CreatedAt}, {2, 2, client.CreatedAt}, {1, 4, client.CreatedAt - 1},
	} {
		row := model.WarpRegistration{ClientID: client.Id, ProfileID: item.profile, Number: item.number, OwnerCreated: item.owner, Error: registrationRejected}
		requireOK(t, db.Create(&row).Error)
	}
	for _, stale := range [][]RetrySlot{
		nil, {}, {{Number: 1}}, {{Number: 1}, {Number: 2}}, {{Number: 1}, {Number: 1}}, {{Number: 3}, {Number: 1}},
	} {
		if err := RetryIfCurrent(db, client.Id, 1, stale); !errors.Is(err, ErrRetryChanged) {
			t.Fatal("different slot list was accepted")
		}
	}
	requireOK(t, RetryIfCurrent(db, client.Id, 1, []RetrySlot{{Number: 1}, {Number: 3}}))
}

// Read exactly the fields a browser can copy from a status response. Never
// build the plan from private database columns or the registrar callback.
func browserPlan(t *testing.T, status Status) []RetrySlot {
	t.Helper()
	raw, err := json.Marshal(status.Entries)
	requireOK(t, err)
	var plan []RetrySlot
	requireOK(t, json.Unmarshal(raw, &plan))
	return plan
}

func TestRetryAfterTwoUnansweredPosts(t *testing.T) {
	db := testStore(t)
	client := assigned(t, db, 1)
	requireOK(t, db.Create(&ipmodel.ClientRule{ClientID: client.Id, CreatedAt: client.CreatedAt, Limit: 1}).Error)
	posts := 0
	loseReply := func() []RetrySlot {
		t.Helper()
		_, err := step(t.Context(), db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
			if posts > 0 && c.PrivateKey != "fixture" {
				t.Fatal("retry replaced the pending key")
			}
			c.PrivateKey = "fixture"
			requireOK(t, save(c))
			posts++
			return c, errors.New("response lost")
		})
		requireOK(t, err)
		if drain(t, db, 0) != 0 {
			t.Fatal("automatic resubmission")
		}
		status, err := ReadStatus(db, client.Id)
		requireOK(t, err)
		checkUncertainStatus(t, status, true)
		return browserPlan(t, status)
	}

	stale := loseReply()
	requireOK(t, RetryIfCurrent(db, client.Id, 1, stale))
	fresh := loseReply()
	if err := RetryIfCurrent(db, client.Id, 1, stale); !errors.Is(err, ErrRetryChanged) {
		t.Error("second tab reused an earlier confirmation after another lost response")
	}
	if calls := drain(t, db, 0); calls != 0 {
		t.Fatalf("stale confirmation triggered %d extra calls", calls)
	}
	requireOK(t, RetryIfCurrent(db, client.Id, 1, fresh))
	if posts != 2 || drain(t, db, 0) != 1 {
		t.Fatal("fresh confirmation must allow exactly one more registration")
	}
}
