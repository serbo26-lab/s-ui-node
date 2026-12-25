package panel

import (
	"net/netip"
	"testing"
	"time"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/antiabuse/wire"
	"github.com/alireza0/s-ui/database/model"
)

func excessStore(t *testing.T) *Store {
	t.Helper()
	s := newStore(t)
	if err := s.db.AutoMigrate(&model.Client{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []model.Client{{Id: 1, Name: "synthetic-one", CreatedAt: 100}, {Id: 2, Name: "synthetic-two", CreatedAt: 200}} {
		if err := s.db.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestConfirmedExcessPersistsOncePerEpisode(t *testing.T) {
	s := excessStore(t)
	now := time.Unix(1000, 0)
	c := &Controller{store: s, now: func() time.Time { return now }}
	w := &work{clients: map[string]uint{"1:100": 1}}
	view := &statusView{clients: map[uint]ClientStatus{}}
	denied := []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32")}
	rules := map[string][]wire.Rule{"local": {{Client: "1:100", Denied: denied}}}
	record := func(applied, checking bool, count int) {
		view.clients[1] = ClientStatus{ClientID: 1, Applied: applied, Checking: checking, Denied: count, Limit: 2}
		c.recordEvents(w, rules, view)
	}
	record(false, false, 1)
	rules["local"][0].Denied = nil
	record(true, true, 0)
	assertExcessAt(t, s, 0)
	now = now.Add(time.Minute)
	rules["local"][0].Denied = denied
	record(true, true, 1)
	first := now.Unix()
	assertExcessAt(t, s, first)
	now = now.Add(time.Minute)
	record(true, false, 1)
	assertExcessAt(t, s, first)
	// Different denied IP, same episode; neither polls nor restart move the date.
	now = now.Add(time.Minute)
	rules["local"][0].Denied = []netip.Prefix{netip.MustParsePrefix("192.0.2.2/32")}
	record(true, false, 1)
	c = &Controller{store: s, now: func() time.Time { return now }}
	record(true, false, 1)
	assertExcessAt(t, s, first)
	rules["local"][0].Denied = nil
	record(false, false, 0)
	record(true, true, 0)
	assertExcessAt(t, s, first)
	record(true, false, 0)
	now = now.Add(time.Minute)
	rules["local"][0].Denied = denied
	record(true, false, 1)
	assertExcessAt(t, s, now.Unix())
	records, err := s.FilteredEvents(0, 100, EventFilter{ClientID: 1, ConfirmedOnly: true})
	if err != nil || len(records) != 2 || records[0].At != now.Unix() || records[1].At != first {
		t.Fatalf("confirmed episodes: %+v, %v", records, err)
	}
	if err := s.PruneEvents(now.Add(8 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	assertExcessAt(t, s, now.Unix())
}

func assertExcessAt(t *testing.T, s *Store, want int64) {
	t.Helper()
	history, err := s.ExcessHistory([]uint{1, 2})
	if err != nil || len(history) != 2 || history[1].LastExceededAt != want || history[2].LastExceededAt != 0 {
		t.Fatalf("unexpected client history: %+v, %v", history, err)
	}
}

func TestExcessStatusDoesNotReuseOldClientIdentity(t *testing.T) {
	s := excessStore(t)
	if err := s.db.Create(&ipmodel.Excess{ClientID: 1, CreatedAt: 100, LastExceededAt: 800, Active: true}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Unix(900, 0)
	c := &Controller{store: s, now: func() time.Time { return now }}
	result := c.Status([]uint{1, 2})
	if len(result.Clients) != 2 || *result.Clients[0].LastExceededAt != 800 || *result.Clients[1].LastExceededAt != 0 {
		t.Fatal("durable history unavailable independently of current observation")
	}
	if err := s.db.Model(&model.Client{}).Where("id = ?", 1).Update("created_at", 300).Error; err != nil {
		t.Fatal(err)
	}
	c.status.Store(&statusView{enabled: true, updated: now, clients: map[uint]ClientStatus{
		1: {ClientID: 1, CreatedAt: 100, Limit: 4, Available: true},
	}})
	result = c.Status([]uint{1})
	row := result.Clients[0]
	if row.Available || row.CreatedAt != 300 || row.LastExceededAt == nil || *row.LastExceededAt != 0 {
		t.Fatalf("old client's observation or history leaked: %+v", row)
	}
	if err := DeleteClientPolicies(s.db, []uint{1}); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := s.db.Model(&ipmodel.Excess{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("deleted client retained persistent excess")
	}
}

func TestHistoryReadDoesNotWriteFromJournal(t *testing.T) {
	s := excessStore(t)
	if err := s.db.Create(&ipmodel.Event{ClientID: 1, CreatedAt: 100, At: 500, Code: "admission_changed", Denied: 2}).Error; err != nil {
		t.Fatal(err)
	}
	// Direct journal reads do not mutate persistent timestamps. Upgrade
	// backfill is handled only during database schema initialization.
	assertExcessAt(t, s, 0)
}
