package agent

import (
	"net/netip"
	"testing"
	"time"

	ipruntime "github.com/alireza0/s-ui/antiabuse/runtime"
	"github.com/alireza0/s-ui/antiabuse/wire"
)

func TestNeighborAccessPreservesObservationWithoutRenewingDecision(t *testing.T) {
	s, r, now := newSession(t)
	configure(t, s, "scope", 1)
	login := ipruntime.Identity{Inbound: "in", User: "user"}
	users := map[ipruntime.Identity]string{login: "client"}
	s.SetAccess(identity, users, nil)
	address := netip.MustParsePrefix("192.0.2.1/32")
	f, err := r.Open(login, address.Addr)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Activity(1)
	page, err := s.State(identity, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	value := wire.Decision{Version: wire.Version, Identity: identity, Scope: "scope", ConfigRevision: 1,
		Boot: page.Boot, Sequence: page.Sequence, Challenge: page.Challenge, Revision: 1,
		Rules: []wire.Rule{{Client: "client", Limit: 1, Complete: true, Denied: []netip.Prefix{address}}}}
	if err := s.Apply(value); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(7 * time.Second)
	next := identity
	next.AccessRevision += 2
	users[ipruntime.Identity{Inbound: "in", User: "other"}] = "neighbor"
	s.SetAccess(next, users, []string{"neighbor"})
	s.SetAccess(next, users, []string{"neighbor"})
	if f.Permit() {
		t.Fatal("neighbor change cleared a current decision")
	}
	page, err = s.State(next, "", 0, 0)
	if err != nil || page.Scope != "scope" || page.Total != 2 {
		t.Fatal("lost activity or configuration", page, err)
	}
	age := page.Entries[0].FirstActivityAgeMillis
	if age == nil || *age != 7000 {
		t.Fatal("neighbor change altered useful activity", page)
	}
	*now = now.Add(8 * time.Second)
	if !f.Permit() {
		t.Fatal("neighbor change extended the original deadline")
	}
}

func TestAccessChangeInvalidatesPendingChallenge(t *testing.T) {
	s, _, _ := newSession(t)
	configure(t, s, "scope", 1)
	page, err := s.State(identity, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	changed := identity
	changed.AccessRevision++
	s.SetAccess(changed, nil, nil)
	if _, err := s.State(changed, page.Boot, page.Sequence, 0); err != ErrConflict {
		t.Fatal("continued across an access change", err)
	}
	for _, id := range []wire.Identity{identity, changed} {
		value := wire.Decision{Version: wire.Version, Identity: id, Scope: "scope", ConfigRevision: 1,
			Boot: page.Boot, Sequence: page.Sequence, Challenge: page.Challenge, Revision: 1}
		if err := s.Apply(value); err != ErrConflict {
			t.Fatal("old challenge survived", err)
		}
	}
}

func TestIdentityReplacementStartsWithNoConfiguration(t *testing.T) {
	for _, changed := range []wire.Identity{
		{NodeID: 2, Epoch: identity.Epoch, AccessRevision: 3},
		{NodeID: 1, Epoch: "other", AccessRevision: 3},
		identity,
	} {
		s, _, _ := newSession(t)
		configure(t, s, "scope", 1)
		current := identity
		current.AccessRevision++
		s.SetIdentity(current)
		s.SetIdentity(changed)
		page, err := s.State(changed, "", 0, 0)
		if err != nil || page.ConfigRevision != 0 || page.Scope != "" {
			t.Fatalf("reused configuration after identity change: %+v %v", page, err)
		}
	}
}
