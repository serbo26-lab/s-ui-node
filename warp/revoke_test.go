package warp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func TestExpiryRequiresBothConditions(t *testing.T) {
	db := testStore(t)
	c := assigned(t, db, 1)
	if drain(t, db, 0) != 3 {
		t.Fatal("missing initial registrations")
	}
	now := time.Now().Unix()
	for _, tc := range []struct {
		enabled bool
		expiry  int64
	}{
		{false, 0}, {false, -1}, {false, now + 3600}, {true, now},
	} {
		requireOK(t, db.Model(&c).Updates(map[string]any{"enable": tc.enabled, "expiry": tc.expiry}).Error)
		requireOK(t, QueueExpired(db, now))
		status, err := ReadStatus(db, c.Id)
		requireOK(t, err)
		for _, entry := range status.Entries {
			if entry.Action != "" {
				t.Fatal("revoked without both conditions", tc)
			}
		}
	}
}

func TestExpiredRegistrationRenewal(t *testing.T) {
	t.Run("single", func(t *testing.T) { checkRenewal(t, false, 1) })
	t.Run("fixed", func(t *testing.T) { checkRenewal(t, false, 2) })
	t.Run("ip_limit", func(t *testing.T) { checkRenewal(t, true, 1) })
}

func checkRenewal(t *testing.T, byIP bool, count uint32) {
	t.Helper()
	db := testStore(t)
	c := assigned(t, db, 1, 2)
	if drain(t, db, 0) != 6 {
		t.Fatal("missing initial registrations")
	}
	old, err := Subscription(db, c)
	requireOK(t, err)
	c.Enable = false
	c.Expiry = time.Now().Unix() - 1
	requireOK(t, db.Model(&c).Updates(map[string]any{"enable": false, "expiry": c.Expiry}).Error)
	requireOK(t, SaveAssignments(db, &c))
	worked, err := registerNext(t.Context(), db, func(context.Context, Credentials, func(Credentials) error) (Credentials, error) {
		t.Fatal("issued keys while expired")
		return Credentials{}, nil
	})
	requireOK(t, err)
	if !worked {
		t.Fatal("expected expired assignment to leave the queue")
	}
	requireOK(t, SetRegistrationPolicy(db, RegistrationPolicy{ByIP: byIP, FixedCount: count}))
	c.Enable = true
	c.Expiry += 3600
	requireOK(t, db.Model(&c).Updates(map[string]any{"enable": true, "expiry": c.Expiry}).Error)
	requireOK(t, SaveAssignments(db, &c))
	pending, err := Subscription(db, c)
	requireOK(t, err)
	if len(pending) != 0 {
		t.Fatal("renewal republished old credentials")
	}
	revokeExpiredKeys(t, db, len(old))
	want := 2 * int(count)
	if byIP {
		want = 6
	}
	if drain(t, db, 0) != want {
		t.Fatal("wrong number of registrations on renewal")
	}
	fresh, err := Subscription(db, c)
	requireOK(t, err)
	if len(fresh) != want || old[0].Proxy["private-key"] == fresh[0].Proxy["private-key"] {
		t.Fatal("renewal did not issue fresh keys")
	}
}

func revokeExpiredKeys(t *testing.T, db *gorm.DB, count int) {
	t.Helper()
	for range count {
		worked, err := runRevocation(t.Context(), db, func(_ context.Context, id, token string) error {
			if id == "" || token == "" {
				t.Fatal("missing provider identity")
			}
			return nil
		})
		requireOK(t, err)
		if !worked {
			t.Fatal("lost expiry work")
		}
	}
}

func TestRegistrationActions(t *testing.T) {
	for _, action := range []string{removeAction, replaceAction} {
		t.Run(action, func(t *testing.T) { checkRegistrationAction(t, action) })
	}
}

func checkRegistrationAction(t *testing.T, action string) {
	t.Helper()
	db := testStore(t)
	c := assigned(t, db, 1)
	drain(t, db, 0)
	original, err := Subscription(db, c)
	requireOK(t, err)
	status, err := ReadStatus(db, c.Id)
	requireOK(t, err)
	cmd := RevokeCommand{Client: c.Id, Profile: 1, Number: 2, Action: action, Revision: "stale"}
	if !errors.Is(QueueRevocation(db, cmd), ErrRetryChanged) {
		t.Fatal("accepted stale registration")
	}
	cmd.Revision = status.Entries[1].Revision
	requireOK(t, QueueRevocation(db, cmd))
	if QueueRevocation(db, cmd) == nil {
		t.Fatal("accepted duplicate")
	}
	_, err = runRevocation(t.Context(), db, func(context.Context, string, string) error { return errors.New("offline") })
	requireOK(t, err)
	status, err = ReadStatus(db, c.Id)
	requireOK(t, err)
	if status.Entries[1].RevokeAfter == 0 || status.Entries[1].Published {
		t.Fatal("failed revocation not queued")
	}
	requireOK(t, db.Model(&model.WarpRegistration{}).Where("number = 2").Update("revoke_after", 0).Error)
	_, err = runRevocation(t.Context(), db, func(context.Context, string, string) error { return nil })
	requireOK(t, err)
	requireOK(t, SaveAssignments(db, &c))
	calls := drain(t, db, 0)
	after, err := Subscription(db, c)
	requireOK(t, err)
	if action == removeAction && (calls != 0 || len(after) != 2) {
		t.Fatal("manual removal was undone")
	}
	if action == replaceAction && (calls != 1 || len(after) != 3 || after[1].Proxy["private-key"] == original[1].Proxy["private-key"]) {
		t.Fatal("wrong replacement")
	}
	if after[0].Proxy["private-key"] != original[0].Proxy["private-key"] || after[len(after)-1].Proxy["private-key"] != original[2].Proxy["private-key"] {
		t.Fatal("other keys changed")
	}
}
