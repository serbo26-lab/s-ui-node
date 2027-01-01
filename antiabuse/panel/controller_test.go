package panel

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/alireza0/s-ui/antiabuse/engine"
	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	ipruntime "github.com/alireza0/s-ui/antiabuse/runtime"
	"github.com/alireza0/s-ui/database/model"
)

func localController(t *testing.T) (*Controller, *ipruntime.Runtime, *time.Time) {
	t.Helper()
	s := newStore(t)
	if err := s.db.AutoMigrate(&model.Client{}, &model.Inbound{}, &model.ClientNode{}, &model.Node{}, &model.NodeAccessState{}); err != nil {
		t.Fatal(err)
	}
	inbound := model.Inbound{Id: 1, Enable: true, Type: "socks", Tag: "local", Options: json.RawMessage(`{}`)}
	client := model.Client{Id: 1, CreatedAt: 100, Enable: true, Name: "client", Group: "group",
		Inbounds: json.RawMessage(`[1]`), Config: json.RawMessage(`{"socks":{"username":"user","password":"test-only"}}`)}
	for _, value := range []any{&inbound, &client} {
		if err := s.db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	v := config(t, s)
	v.Enabled = true
	v.Groups = []ipmodel.GroupRule{{Group: "group", Limit: 1}}
	if _, err := s.SaveConfiguration(v); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	runtime, err := ipruntime.New(engine.DefaultProfile(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewController(s, runtime, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	c.now, c.scope = func() time.Time { return now }, "controller"
	c.tick(context.Background())
	return c, runtime, &now
}

func nativeFlow(t *testing.T, runtime *ipruntime.Runtime, address string) *ipruntime.Flow {
	t.Helper()
	ip := netip.MustParseAddr(address)
	f, err := runtime.Open(ipruntime.Identity{Inbound: "local", User: "user"}, func() netip.Addr { return ip })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	return f
}

func TestSourcePolicyChangeRestartsConfirmation(t *testing.T) {
	c, runtime, now := localController(t)
	first, second := nativeFlow(t, runtime, "192.0.2.1"), nativeFlow(t, runtime, "192.0.2.2")
	c.tick(context.Background())
	*now = now.Add(95 * time.Second)
	first.Activity(1)
	second.Activity(1)
	c.tick(context.Background())
	*now = now.Add(15 * time.Second)
	first.Activity(1)
	second.Activity(1)
	c.tick(context.Background())
	config, err := c.Configuration()
	if err != nil {
		t.Fatal(err)
	}
	config.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	if _, err := c.SaveConfiguration(config); err != nil {
		t.Fatal(err)
	}
	c.tick(context.Background())
	*now = now.Add(15 * time.Second)
	first.Activity(1)
	second.Activity(1)
	c.tick(context.Background())
	status := c.Status([]uint{1}).Clients[0]
	if status.Denied != 0 {
		t.Fatal("confirmation from an earlier source policy was reused")
	}
}

func TestControllerLocalOnlyCountsWithoutAnyNodes(t *testing.T) {
	c, runtime, _ := localController(t)
	f := nativeFlow(t, runtime, "192.0.2.1")
	f.Activity(1)
	c.tick(context.Background())
	status := c.Status([]uint{1})
	rows := status.Clients
	if !status.Enabled || len(rows) != 1 || rows[0].Limit != 1 || !rows[0].Available || rows[0].ActiveCount == nil || *rows[0].ActiveCount != 1 {
		t.Fatalf("local-only control unavailable: %+v", rows)
	}
}

func TestControllerTransitionsAndReopensPreviouslyRejectedIP(t *testing.T) {
	c, runtime, now := localController(t)
	a := nativeFlow(t, runtime, "192.0.2.1")
	a.Activity(1)
	c.tick(context.Background())
	*now = now.Add(time.Second)
	b := nativeFlow(t, runtime, "192.0.2.2")
	b.Activity(1)
	c.tick(context.Background())
	status := c.Status([]uint{1})
	rows := status.Clients
	if !rows[0].Checking || *rows[0].ActiveCount != 2 {
		t.Fatal("temporary excess hidden from count")
	}
	for _, seconds := range []int{90, 30} {
		*now = now.Add(time.Duration(seconds) * time.Second)
		a.Activity(1)
		b.Activity(1)
		c.tick(context.Background())
	}
	if b.Permit() || !a.Permit() {
		t.Fatal("confirmed excess did not preserve incumbent")
	}
	for range 5 {
		*now = now.Add(10 * time.Second)
		if b.Permit() {
			t.Fatal("occupied slot admitted a rejected retry")
		}
		c.tick(context.Background())
	}
	*now = now.Add(11 * time.Second)
	if b.Permit() {
		t.Fatal("test expected refusal before source refresh")
	}
	c.tick(context.Background())
	if !b.Permit() {
		t.Fatal("free local slot did not reopen previous rejection")
	}
}

func TestControllerDuplicateUsernameMarksBothClientsIncomplete(t *testing.T) {
	c, _, _ := localController(t)
	duplicate := model.Client{Id: 2, CreatedAt: 200, Name: "other", Group: "group", Enable: true,
		Inbounds: json.RawMessage(`[1]`), Config: json.RawMessage(`{"socks":{"username":"user","password":"other-only"}}`)}
	if err := c.store.db.Create(&duplicate).Error; err != nil {
		t.Fatal(err)
	}
	c.tick(context.Background())
	status := c.Status([]uint{1, 2})
	rows := status.Clients
	for _, row := range rows {
		if row.Available || row.ActiveCount != nil {
			t.Fatal("ambiguous authentication presented as full coverage")
		}
	}
}

func TestControllerDisabledAndStaleCountersAreNotZero(t *testing.T) {
	c, _, now := localController(t)
	*now = now.Add(15 * time.Second)
	status := c.Status([]uint{1})
	rows := status.Clients
	if rows[0].Available || rows[0].ActiveCount != nil {
		t.Fatal("old count presented as fresh")
	}
	v := config(t, c.store)
	v.Enabled = false
	if _, err := c.SaveConfiguration(v); err != nil {
		t.Fatal(err)
	}
	c.tick(context.Background())
	status = c.Status([]uint{1})
	rows = status.Clients
	if status.Enabled || rows[0].ActiveCount != nil {
		t.Fatal("disabled module still advertised current observations")
	}
}

func TestReenableWaitsForNewNodeObservations(t *testing.T) {
	c, _, now := localController(t)
	ctx := context.Background()
	// A remote-only client has no usable data until its node reports.
	if err := c.store.db.Model(&model.Client{}).Where("id = ?", 1).Update("inbounds", json.RawMessage(`[]`)).Error; err != nil {
		t.Fatal(err)
	}
	if err := c.store.db.Create(&model.ClientNode{ClientId: 1, NodeId: 7, Active: true}).Error; err != nil {
		t.Fatal(err)
	}
	c.tick(ctx)
	observe := func(sequence uint64, entries ...engine.Observation) ClientStatus {
		t.Helper()
		report := engine.Snapshot{Source: "node:7", Boot: "current", Sequence: sequence, Complete: true, Entries: entries}
		c.engine.SetSource(report.Source, report.Boot)
		if err := c.engine.Accept(report, *now, *now); err != nil {
			t.Fatal(err)
		}
		c.tick(ctx)
		return c.Status([]uint{1}).Clients[0]
	}
	age := time.Duration(0)
	active := engine.Observation{Client: "1:100", Address: netip.MustParseAddr("192.0.2.1"), ActivityAge: &age}
	if before := observe(1, active); !before.Available || before.ActiveCount == nil || *before.ActiveCount != 1 {
		t.Fatal("expected one active address before disabling control")
	}
	for _, enabled := range []bool{false, true} {
		value := config(t, c.store)
		value.Enabled = enabled
		if _, err := c.SaveConfiguration(value); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Second)
		c.tick(ctx)
		status := c.Status([]uint{1})
		row := status.Clients[0]
		if status.Enabled != enabled || row.Available || row.ActiveCount != nil || row.Applied {
			t.Fatalf("enabled=%t: reported a count before the next observation", enabled)
		}
	}
	if empty := observe(2); !empty.Available || empty.ActiveCount == nil || *empty.ActiveCount != 0 {
		t.Fatal("missing confirmed zero after re-enabling control")
	}
	if fresh := observe(3, active); !fresh.Available || fresh.ActiveCount == nil || *fresh.ActiveCount != 1 {
		t.Fatal("missing new activity after re-enabling control")
	}
}

func TestCombinedUpdatesPreserveOnlyUninterruptedActivity(t *testing.T) {
	c, runtime, now := localController(t)
	ctx := context.Background()
	flow := nativeFlow(t, runtime, "192.0.2.1")
	flow.Activity(1)
	c.tick(ctx)
	// Changing another group and the default limit, even twice before the next tick, must
	// not discard an unrelated client's observations.
	stale := config(t, c.store)
	for _, limit := range []uint32{2, 3} {
		value := config(t, c.store)
		value.DefaultLimit = limit
		value.Groups = []ipmodel.GroupRule{{Group: "group", Limit: 1}, {Group: "other", Limit: limit}}
		if _, err := c.SaveConfiguration(value); err != nil {
			t.Fatal(err)
		}
	}
	stale.Enabled = false
	if _, err := c.SaveConfiguration(stale); !errors.Is(err, ErrConflict) {
		t.Fatal("expected a stale disable to be rejected")
	}
	*now = now.Add(time.Second)
	c.tick(ctx)
	if count := c.Status([]uint{1}).Clients[0].ActiveCount; count == nil || *count != 1 {
		t.Fatal("unrelated changes discarded an active address")
	}

	// Both successful saves share one wake-up. No tick observes Enabled=false.
	for _, enabled := range []bool{false, true} {
		value := config(t, c.store)
		value.Enabled = enabled
		if _, err := c.SaveConfiguration(value); err != nil {
			t.Fatal(err)
		}
	}
	if c.Status([]uint{1}).Clients[0].Available {
		t.Error("old count remained visible while the new settings were pending")
	}
	*now = now.Add(time.Second)
	c.tick(ctx)
	if count := c.Status([]uint{1}).Clients[0].ActiveCount; count == nil || *count != 0 {
		t.Fatal("pre-disable local traffic survived coalesced notifications")
	}
	flow.Activity(1)
	c.tick(ctx)
	if count := c.Status([]uint{1}).Clients[0].ActiveCount; count == nil || *count != 1 {
		t.Fatal("an existing flow could not report new activity")
	}
}
