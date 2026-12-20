package runtime

import (
	"net/netip"
	"testing"
)

func TestUnchangedClientKeepsReservationAndDropsOnlyRevokedRules(t *testing.T) {
	r, _ := newRuntime(t)
	decision(t, r, 1, []netip.Prefix{prefix(sourceA)}, nil)
	b := openFlow(t, r, sourceB)
	b.Activity(1)
	login := Identity{Inbound: "in", User: "user"}
	other := Identity{Inbound: "in", User: "neighbor"}
	r.SetUsers(map[Identity]string{login: "client", other: "other"})
	r.SetIncomplete([]string{"other"})
	r.SetIncomplete(nil)
	c := netip.MustParseAddr("192.0.2.3")
	if _, err := r.Open(login, func() netip.Addr { return c }); err != ErrDenied {
		t.Fatal("a neighbor obtained a second provisional slot for this client", err)
	}
	b.Close()
	r.SetUsers(map[Identity]string{other: "other"})
	r.SetUsers(map[Identity]string{login: "client", other: "other"})
	if got := r.Report("local").Snapshot; len(got.Entries) != 0 {
		t.Fatal("revoked client retained activity", got)
	}
	openFlow(t, r, c)
}

func TestIncompleteBindingRevokesOnlyAffectedRule(t *testing.T) {
	r, _ := newRuntime(t)
	a := openFlow(t, r, sourceA)
	decision(t, r, 1, nil, []netip.Prefix{prefix(sourceA)})
	r.SetIncomplete([]string{"other"})
	if a.Permit() {
		t.Fatal("incomplete coverage of other client erased restriction")
	}
	r.SetIncomplete([]string{"client", "other"})
	if !a.Permit() {
		t.Fatal("incomplete coverage retained restriction")
	}
}
