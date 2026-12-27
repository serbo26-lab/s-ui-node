package warp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
)

func TestFixedCountPerClientAndProfile(t *testing.T) {
	db := testStore(t)
	requireOK(t, SetIPLimitMode(db, false))
	first := assigned(t, db, 1, 2)
	if drain(t, db, 0) != 2 {
		t.Fatal("expected one key per profile")
	}

	two := RegistrationPolicy{FixedCount: 2}
	requireOK(t, SetRegistrationPolicy(db, two))
	second := assigned(t, db, 1)
	if drain(t, db, 0) != 4 {
		t.Fatal("expected two missing keys and two new ones")
	}
	status, err := ReadStatus(db, first.Id)
	requireOK(t, err)
	if status.Source != "fixed" || status.Limit != 2 || len(status.Entries) != 4 {
		t.Fatal("client status did not reflect fixed policy")
	}
	before, err := Subscription(db, first)
	requireOK(t, err)
	other, err := Subscription(db, second)
	requireOK(t, err)
	if len(before) != 4 || before[1].ProfileID != 1 || before[2].ProfileID != 2 || len(other) != 2 {
		t.Fatal("expected two published registrations per assigned profile")
	}

	requireOK(t, SetIPLimitMode(db, false))
	reduced, err := Subscription(db, first)
	requireOK(t, err)
	if len(reduced) != 2 || reduced[0].ProfileID == reduced[1].ProfileID {
		t.Fatal("reduction did not apply immediately to both profiles")
	}
	if before[0].ChainLabel != "" || reduced[0].ChainLabel == "" || reduced[0].Name != before[0].Name {
		t.Fatal("only a single-slot chain can omit the slot number, its dialer must keep it")
	}
	requireOK(t, SetRegistrationPolicy(db, two))
	if drain(t, db, 0) != 0 {
		t.Fatal("re-enabling stored keys issued new registrations")
	}
	after, err := Subscription(db, first)
	requireOK(t, err)
	requireSameRegistrations(t, before, after)

	requireOK(t, SetIPLimitMode(db, true))
	policy, err := ReadRegistrationPolicy(db)
	requireOK(t, err)
	if !policy.ByIP || policy.FixedCount != 2 || drain(t, db, 0) != 3 {
		t.Fatal("switch to group limit did not retain the fixed target")
	}
	requireOK(t, SetRegistrationPolicy(db, two))
	if drain(t, db, 0) != 0 || Request(db, second.Id, 1, true) == nil {
		t.Fatal("unexpected surplus registration in fixed mode")
	}
}

func requireSameRegistrations(t *testing.T, before, after []Tunnel) {
	t.Helper()
	if len(after) != len(before) {
		t.Fatal("missing retained registrations")
	}
	for i := range before {
		if before[i].Proxy["private-key"] != after[i].Proxy["private-key"] {
			t.Fatal("stored registration changed")
		}
	}
}

func TestFixedCountRestoresOnlyRemovedSlot(t *testing.T) {
	db := testStore(t)
	requireOK(t, SetRegistrationPolicy(db, RegistrationPolicy{FixedCount: 2}))
	c := assigned(t, db, 1)
	drain(t, db, 0)
	status, err := ReadStatus(db, c.Id)
	requireOK(t, err)
	requireOK(t, QueueRevocation(db, RevokeCommand{
		Client: c.Id, Profile: 1, Number: 1, Action: removeAction, Revision: status.Entries[0].Revision,
	}))
	revokeExpiredKeys(t, db, 1)
	requireOK(t, SaveAssignments(db, &c))
	if drain(t, db, 0) != 0 {
		t.Fatal("client edit restored a removed registration")
	}
	requireOK(t, Request(db, c.Id, 1, true))
	if drain(t, db, 0) != 1 || Request(db, c.Id, 1, true) == nil {
		t.Fatal("expected a single manual restoration")
	}
}

func TestFixedCountDuringProviderPause(t *testing.T) {
	db := testStore(t)
	requireOK(t, SetIPLimitMode(db, false))
	c := assigned(t, db, 1)
	drain(t, db, 0)
	requireOK(t, SetRegistrationPolicy(db, RegistrationPolicy{FixedCount: 2}))
	until := time.Now().Add(time.Minute)
	_, err := step(t.Context(), db, func(context.Context, Credentials, func(Credentials) error) (Credentials, error) {
		return Credentials{}, &RateLimitError{Until: until}
	})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatal("expected provider pause")
	}
	requireOK(t, SetIPLimitMode(db, false))
	requirePause(t, db, c.Id, until.UnixMilli())
	requireOK(t, db.Model(&model.WarpProviderState{}).Where("id = 1").Update("retry_after", 0).Error)
	if drain(t, db, 0) != 0 {
		t.Fatal("resumed a surplus registration after reducing the target")
	}
}

func TestUpgradeWarpPolicy(t *testing.T) {
	db := testStore(t)
	requireOK(t, db.Migrator().DropTable(&model.WarpProviderState{}))
	requireOK(t, db.Exec("CREATE TABLE warp_provider_states (id integer PRIMARY KEY, by_ip numeric, retry_after integer)").Error)
	requireOK(t, db.Exec("INSERT INTO warp_provider_states VALUES (1, 1, 123456)").Error)
	requireOK(t, db.AutoMigrate(&model.WarpProviderState{}))
	var state model.WarpProviderState
	requireOK(t, db.First(&state, 1).Error)
	if !state.ByIP || state.FixedCount != 1 || state.RetryAfter != 123456 {
		t.Fatal("upgrade changed the existing policy or pause")
	}
}
