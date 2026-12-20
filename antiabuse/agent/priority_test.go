package agent

import (
	"net/netip"
	"testing"
	"time"

	ipruntime "github.com/alireza0/s-ui/antiabuse/runtime"
)

func TestAdjacentLimitChangeKeepsActivity(t *testing.T) {
	s, r, now := newSession(t)
	configure(t, s, "scope", 10)
	login := ipruntime.Identity{Inbound: "in", User: "user"}
	r.SetUsers(map[ipruntime.Identity]string{login: "client"})
	f, err := r.Open(login, func() netip.Addr { return netip.MustParseAddr("192.0.2.2") })
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Activity(1)
	*now = now.Add(7 * time.Second)
	configure(t, s, "scope", 11)
	page, err := s.State(identity, "", 0, 0)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].ActivityAgeMillis == nil || *page.Entries[0].ActivityAgeMillis != 7000 {
		t.Fatal("limit change erased recent activity", err, page.Entries)
	}
	configure(t, s, "scope", 13)
	page, err = s.State(identity, "", 0, 0)
	if err != nil || len(page.Entries) != 0 {
		t.Fatal("observation retained across potentially disabled revision")
	}
}
