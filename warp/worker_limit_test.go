package warp

import (
	"context"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// Slot 2 can be the first successful registration. A limit change while
// Add is pending must schedule a missing slot without authorizing a lost POST.
func TestManualAddWithOlderFailureAndHigherLimit(t *testing.T) {
	for _, tc := range []struct {
		name      string
		err       error
		wantCalls int
		uncertain bool
	}{
		{"rejected", ErrRegistrationRejected, 2, false},
		{"lost", context.DeadlineExceeded, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testStore(t)
			c := assigned(t, db, 1)
			rule := ipmodel.ClientRule{ClientID: c.Id, CreatedAt: c.CreatedAt, Limit: 1}
			requireOK(t, db.Create(&rule).Error)
			key, err := wgtypes.GeneratePrivateKey()
			requireOK(t, err)
			_, err = step(t.Context(), db, func(context.Context, Credentials, func(Credentials) error) (Credentials, error) {
				return Credentials{PrivateKey: key.String()}, tc.err
			})
			requireOK(t, err)
			if drain(t, db, 0) != 0 {
				t.Fatal("unexpected automatic retry")
			}
			requireOK(t, Request(db, c.Id, 1, true))
			requireOK(t, db.Model(&rule).Update("limit", 2).Error)
			requireOK(t, SaveAssignments(db, &c))
			calls := drain(t, db, 0)
			list, err := Subscription(db, c)
			requireOK(t, err)
			status, err := ReadStatus(db, c.Id)
			requireOK(t, err)
			if calls != tc.wantCalls || len(list) != tc.wantCalls {
				t.Errorf("got %d calls and %d published devices, want %d", calls, len(list), tc.wantCalls)
			}
			if len(status.Entries) != 2 || status.Entries[0].Uncertain != tc.uncertain || !status.Entries[1].Published || len(status.Busy) != 0 {
				t.Fatalf("unexpected status after manual addition: %d entries, %d busy", len(status.Entries), len(status.Busy))
			}
		})
	}
}
