package warp

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

func TestRegistrarSpacingAcrossAssignments(t *testing.T) {
	db := testStore(t)
	assigned(t, db, 1, 2)
	key, err := wgtypes.GeneratePrivateKey()
	requireOK(t, err)
	synctest.Test(t, func(t *testing.T) {
		calls := make(chan time.Time, 8)
		stop := Start(db, func(_ context.Context, _ Credentials, _ func(Credentials) error) (Credentials, error) {
			calls <- time.Now()
			return Credentials{"fixture", "fixture", "fixture", key.String(), "192.0.2.1", "2001:db8::1", key.PublicKey().String(), []int{1, 2, 3}, "gateway.test", 2408}, nil
		}, nil)
		defer stop()
		var last time.Time
		for i := 0; i < 6; i++ {
			select {
			case at := <-calls:
				if i > 0 && at.Sub(last) != 10*time.Second {
					t.Fatalf("interval %d: %s", i, at.Sub(last))
				}
				last = at
				Notify()
			case <-time.After(11 * time.Second):
				t.Fatalf("missing registration %d", i)
			}
		}
	})
}
