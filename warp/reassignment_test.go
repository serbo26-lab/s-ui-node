package warp

import (
	"context"
	"errors"
	"testing"
	"time"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database/model"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"gorm.io/gorm"
)

func reassign(t *testing.T, db *gorm.DB, client model.Client) {
	t.Helper()
	for _, ids := range [][]uint{{}, {1}} {
		client.WarpProfiles = &ids
		requireOK(t, db.Transaction(func(tx *gorm.DB) error {
			return SaveAssignments(tx, &client)
		}))
	}
}

func requireFreshAssignment(t *testing.T, db *gorm.DB, clientID uint) {
	t.Helper()
	var a model.WarpAssignment
	requireOK(t, db.Where(byPair, clientID, 1).First(&a).Error)
	if a.Cursor != 1 || a.Slot != 0 || a.Retry || a.Manual {
		t.Errorf("replacement inherited cursor=%d slot=%d retry=%t manual=%t", a.Cursor, a.Slot, a.Retry, a.Manual)
	}
}

// Two interrupted POSTs, followed by an explicit retry of the first device.
func pendingRetry(t *testing.T, db *gorm.DB) (model.Client, []string) {
	t.Helper()
	client := assigned(t, db, 1)
	requireOK(t, db.Create(&ipmodel.ClientRule{ClientID: client.Id, CreatedAt: client.CreatedAt, Limit: 2}).Error)
	var keys []string
	for range 2 {
		_, err := step(t.Context(), db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
			key, err := wgtypes.GeneratePrivateKey()
			requireOK(t, err)
			c.PrivateKey = key.String()
			keys = append(keys, c.PrivateKey)
			requireOK(t, save(c))
			return c, errors.New("response lost")
		})
		requireOK(t, err)
	}
	if len(keys) != 2 || drain(t, db, 0) != 0 {
		t.Fatal("expected exactly two unconfirmed registrations")
	}
	requireOK(t, db.Model(&ipmodel.ClientRule{}).Where("client_id = ?", client.Id).Update("limit", 1).Error)
	requireOK(t, Request(db, client.Id, 1, false))
	return client, keys
}

func TestReassignmentDuringRetry(t *testing.T) {
	for _, outcome := range []string{"success", "lost", "details_paused", "rejected", "post_paused", "detach_while_paused"} {
		t.Run(outcome, func(t *testing.T) {
			checkReassignedRetry(t, outcome)
		})
	}
}

func checkReassignedRetry(t *testing.T, outcome string) {
	t.Helper()
	db := testStore(t)
	client, keys := pendingRetry(t, db)
	until := time.Now().Add(time.Minute)
	_, err := step(t.Context(), db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
		if c.PrivateKey != keys[0] || c.DeviceID != "" {
			t.Fatal("retry used the wrong device")
		}
		requireOK(t, save(c))
		// Hold the simulated POST response while both editor transactions commit.
		if outcome != "detach_while_paused" {
			reassign(t, db, client)
		}
		switch outcome {
		case "lost":
			return c, errors.New("response lost")
		case "rejected":
			return c, ErrRegistrationRejected
		case "post_paused", "detach_while_paused":
			return c, &RateLimitError{Until: until}
		}
		c.DeviceID, c.Token, c.License = "accepted", "test-token", "test-license"
		requireOK(t, save(c))
		if outcome == "details_paused" {
			return c, &RateLimitError{Until: until}
		}
		return completeRetry(t, c, save)
	})
	if outcome == "detach_while_paused" {
		reassign(t, db, client)
	}
	requireFreshAssignment(t, db, client.Id)
	checkRetryPause(t, db, client.Id, outcome, until, err)
	if outcome == "details_paused" {
		resumeDetails(t, db, keys[0])
	}
	if calls := drain(t, db, 0); calls != 0 {
		t.Fatalf("unexpected registrations after reassignment: %d", calls)
	}
	checkRetryResult(t, db, client.Id, keys, outcome == "success" || outcome == "details_paused")
}

func checkRetryPause(t *testing.T, db *gorm.DB, clientID uint, outcome string, until time.Time, err error) {
	t.Helper()
	switch outcome {
	case "details_paused", "post_paused", "detach_while_paused":
		if !errors.Is(err, ErrRateLimited) {
			t.Fatal("expected a provider pause")
		}
		requirePause(t, db, clientID, until.UnixMilli())
		requireOK(t, db.Model(&model.WarpProviderState{}).Where("id = 1").Update("retry_after", 0).Error)
	default:
		requireOK(t, err)
	}
}

func resumeDetails(t *testing.T, db *gorm.DB, key string) {
	t.Helper()
	_, err := step(t.Context(), db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
		if c.DeviceID != "accepted" || c.PrivateKey != key {
			t.Fatal("resumed without the saved identity")
		}
		return completeRetry(t, c, save)
	})
	requireOK(t, err)
}

func checkRetryResult(t *testing.T, db *gorm.DB, clientID uint, keys []string, accepted bool) {
	t.Helper()
	s, err := ReadStatus(db, clientID)
	requireOK(t, err)
	if len(s.Busy) != 0 || len(s.Entries) != 2 || !s.Entries[1].Uncertain || s.Entries[1].Published {
		t.Fatal("second unconfirmed registration was changed")
	}
	if !accepted {
		if !s.Entries[0].Uncertain {
			t.Fatal("original unanswered request was not marked uncertain")
		}
		return
	}
	details, err := Detail(db, clientID, 1, 1)
	requireOK(t, err)
	if details.PrivateKey != keys[0] || !s.Entries[0].Published {
		t.Fatal("completed registration was not retained")
	}
	requireOK(t, Request(db, clientID, 1, false))
	_, err = step(t.Context(), db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
		if c.PrivateKey != keys[1] {
			t.Fatal("explicit retry did not reuse the second key")
		}
		c.DeviceID, c.Token, c.License = "second", "test-token", "test-license"
		return completeRetry(t, c, save)
	})
	requireOK(t, err)
	if drain(t, db, 0) != 0 {
		t.Fatal("unexpected work after explicit retry")
	}
	details, err = Detail(db, clientID, 1, 2)
	requireOK(t, err)
	if details.PrivateKey != keys[1] {
		t.Fatal("second identity not retained")
	}
}

func completeRetry(t *testing.T, c Credentials, save func(Credentials) error) (Credentials, error) {
	t.Helper()
	key, err := wgtypes.ParseKey(c.PrivateKey)
	requireOK(t, err)
	c.IPv4, c.IPv6 = "192.0.2.3", "2001:db8::3"
	c.PeerKey, c.Reserved, c.Host, c.Port = key.PublicKey().String(), []int{1, 2, 3}, "example.test", 2408
	return c, save(c)
}

func TestReassignmentBeforeRegistrationCheckpoint(t *testing.T) {
	db := testStore(t)
	client := assigned(t, db, 1)
	sent := false
	_, err := step(t.Context(), db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
		reassign(t, db, client)
		key, err := wgtypes.GeneratePrivateKey()
		requireOK(t, err)
		c.PrivateKey = key.String()
		if err := save(c); err != nil {
			return c, err
		}
		sent = true
		return c, errors.New("response lost")
	})
	requireOK(t, err)
	requireFreshAssignment(t, db, client.Id)
	s, err := ReadStatus(db, client.Id)
	requireOK(t, err)
	if sent || len(s.Entries) != 0 {
		t.Fatalf("detached assignment reached POST=%t, saved %d entries", sent, len(s.Entries))
	}
	if drain(t, db, 0) != 3 {
		t.Fatal("new assignment did not use the group limit")
	}
}

func TestReassignmentDuringAutomaticRegistration(t *testing.T) {
	db := testStore(t)
	client := assigned(t, db, 1)
	// Older rows can predate the retry column. Their next job is automatic.
	requireOK(t, db.Model(&model.WarpAssignment{}).Where(byPair, client.Id, 1).Update("retry", nil).Error)
	_, err := step(t.Context(), db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
		key, err := wgtypes.GeneratePrivateKey()
		requireOK(t, err)
		c.PrivateKey = key.String()
		requireOK(t, save(c))
		// Here even the retry flag matches. Only the reserved slot differs.
		reassign(t, db, client)
		c.DeviceID, c.Token, c.License = "accepted", "test-token", "test-license"
		return completeRetry(t, c, save)
	})
	requireOK(t, err)
	requireFreshAssignment(t, db, client.Id)
	if drain(t, db, 0) != 2 {
		t.Fatal("new assignment did not inherit the accepted device")
	}
}

func TestPausedRetryStaysWithCurrentAssignment(t *testing.T) {
	db := testStore(t)
	client, keys := pendingRetry(t, db)
	_, err := step(t.Context(), db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
		requireOK(t, save(c))
		return c, ErrRateLimited
	})
	if !errors.Is(err, ErrRateLimited) || Request(db, client.Id, 1, true) == nil {
		t.Fatal("paused retry did not retain the queue")
	}
	requireOK(t, db.Model(&model.WarpProviderState{}).Where("id = 1").Update("retry_after", 0).Error)
	for _, original := range keys {
		_, err := step(t.Context(), db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
			if c.PrivateKey != original {
				t.Fatal("retry resumed on the wrong key")
			}
			requireOK(t, save(c))
			c.DeviceID, c.Token, c.License = "accepted", "test-token", "test-license"
			return completeRetry(t, c, save)
		})
		requireOK(t, err)
	}
	s, err := ReadStatus(db, client.Id)
	requireOK(t, err)
	if len(s.Entries) != 2 || !s.Entries[0].Published || s.Entries[1].Error != "" || s.Entries[1].Published {
		t.Fatal("retry did not finish both pending devices under the current limit")
	}
}
