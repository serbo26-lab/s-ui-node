package panel

import (
	"context"
	"net/netip"
	"testing"
	"time"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	ipruntime "github.com/alireza0/s-ui/antiabuse/runtime"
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
	assertExcessAt(t, s, 0)
	now = now.Add(time.Minute)
	record(true, false, 1)
	first := now.Unix()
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
	// Old applied admission changes cannot prove that the transition ended.
	assertExcessAt(t, s, 0)
}

// Exercise the actual controller and admission engine, not a hand-crafted
// status: four occupied slots, a fifth IP, and sustained fresh activity.
func TestFourOccupiedSlotsConfirmOnlyAfterTransition(t *testing.T) {
	c, runtime, now := fourSlotController(t)
	flows := fourOccupiedFlows(t, c, runtime)
	*now = now.Add(time.Second)
	fifth := nativeFlow(t, runtime, "192.0.2.5")
	flows = append(flows, fifth)
	fifth.Activity(1)
	c.tick(context.Background())
	assertControllerExcessAt(t, c, 0)
	if !fifth.Permit() || !c.Status([]uint{1}).Clients[0].Checking {
		t.Fatal("fifth address did not receive the transition window")
	}
	*now = now.Add(90 * time.Second)
	activityTick(c, flows)
	assertControllerExcessAt(t, c, 0)
	*now = now.Add(30 * time.Second)
	activityTick(c, flows)
	row := c.Status([]uint{1}).Clients[0]
	if row.Checking || !row.Applied || row.Denied != 1 || fifth.Permit() {
		t.Fatalf("stable fifth address was not restricted: %+v", row)
	}
	assertIncumbentsPermitted(t, flows[:4])
	assertControllerExcessAt(t, c, now.Unix())
	date := now.Unix()
	*now = now.Add(5 * time.Second)
	activityTick(c, flows[:4])
	assertControllerExcessAt(t, c, date)
	if fifth.Permit() {
		t.Fatal("retry occupied a fifth slot")
	}
	flows[0].Close()
	*now = now.Add(61 * time.Second)
	activityTick(c, flows[1:4])
	if !fifth.Permit() {
		t.Fatal("fifth address was not admitted after a slot became free")
	}
	assertControllerExcessAt(t, c, date)
}

func TestFourOccupiedSlotsNetworkHandoverDoesNotConfirmExcess(t *testing.T) {
	c, runtime, now := fourSlotController(t)
	flows := fourOccupiedFlows(t, c, runtime)
	*now = now.Add(time.Second)
	fifth := nativeFlow(t, runtime, "192.0.2.5")
	fifth.Activity(1)
	c.tick(context.Background())
	if !fifth.Permit() {
		t.Fatal("temporary extra address refused")
	}
	flows[0].Close()
	remaining := append(flows[1:], fifth)
	*now = now.Add(61 * time.Second)
	activityTick(c, remaining)
	*now = now.Add(60 * time.Second)
	activityTick(c, remaining)
	row := c.Status([]uint{1}).Clients[0]
	if row.Checking || row.Denied != 0 || !row.Applied {
		t.Fatalf("network handover became restriction: %+v", row)
	}
	assertIncumbentsPermitted(t, remaining)
	assertControllerExcessAt(t, c, 0)
}

func fourSlotController(t *testing.T) (*Controller, *ipruntime.Runtime, *time.Time) {
	t.Helper()
	c, runtime, now := localController(t)
	cfg := config(t, c.store)
	cfg.Groups = []ipmodel.GroupRule{{Group: "group", Limit: 4}}
	if _, err := c.SaveConfiguration(cfg); err != nil {
		t.Fatal(err)
	}
	c.tick(context.Background())
	return c, runtime, now
}

func fourOccupiedFlows(t *testing.T, c *Controller, runtime *ipruntime.Runtime) []*ipruntime.Flow {
	t.Helper()
	var flows []*ipruntime.Flow
	for _, address := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4"} {
		flows = append(flows, nativeFlow(t, runtime, address))
	}
	activityTick(c, flows)
	return flows
}

func activityTick(c *Controller, flows []*ipruntime.Flow) {
	for _, flow := range flows {
		flow.Activity(1)
	}
	c.tick(context.Background())
}

func assertIncumbentsPermitted(t *testing.T, flows []*ipruntime.Flow) {
	t.Helper()
	for _, flow := range flows {
		if !flow.Permit() {
			t.Fatal("an occupied/remaining slot was blocked")
		}
	}
}

func assertControllerExcessAt(t *testing.T, c *Controller, want int64) {
	t.Helper()
	rows := c.Status([]uint{1}).Clients
	if len(rows) != 1 || rows[0].LastExceededAt == nil || *rows[0].LastExceededAt != want {
		t.Fatalf("unexpected panel excess date: %+v, want %d", rows, want)
	}
}
