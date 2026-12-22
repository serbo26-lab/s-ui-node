package core

import (
	"io"
	"net"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/sagernet/sing-box/adapter"
)

// The core validates protocol names, exposes billing names to the panel, and
// charges the same owner only once, even across a detour with a different login.
func TestDetourChargesResolvedOwners(t *testing.T) {
	for _, test := range []struct {
		name         string
		outer, inner TrafficOwner
		wantOwners   int
	}{
		{"panel aliases", TrafficOwner{ID: 1, CreatedAt: 123, Name: "client"}, TrafficOwner{ID: 1, CreatedAt: 123, Name: "client"}, 1},
		{"agent aliases", TrafficOwner{LedgerID: "ledger", Name: "first"}, TrafficOwner{LedgerID: "ledger", Name: "second"}, 1},
		{"different lifetimes", TrafficOwner{ID: 1, CreatedAt: 123, Name: "client"}, TrafficOwner{ID: 1, CreatedAt: 456, Name: "client"}, 2},
		{"different ledgers", TrafficOwner{LedgerID: "first", Name: "shared"}, TrafficOwner{LedgerID: "second", Name: "shared"}, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			tracker := NewSessionTracker()
			tracker.SetTrafficOwners(TrafficOwners{
				{"outer", "entry"}: test.outer,
				{"inner", "exit"}:  test.inner,
			})
			outer := adapter.InboundContext{Inbound: "outer", User: "entry"}
			inner := adapter.InboundContext{Inbound: "inner", User: "exit"}
			tracker.setInboundUsers("outer", map[string]struct{}{"entry": {}}, true)
			tracker.setInboundUsers("inner", map[string]struct{}{"exit": {}}, true)
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			_ = client.SetDeadline(time.Now().Add(5 * time.Second))
			_ = server.SetDeadline(time.Now().Add(5 * time.Second))
			ctx, carrier, ok := tracker.enterConnection(t.Context(), server, outer)
			if !ok {
				t.Fatal("outer login rejected")
			}
			ctx, stream, ok := tracker.enterConnection(ctx, carrier, inner)
			if !ok {
				t.Fatal("inner login rejected")
			}
			routed := tracker.RoutedConnection(ctx, stream, inner, nil, &testOutbound{tag: "out"})
			defer routed.Close()
			go func() {
				_, _ = client.Write([]byte("up"))
				_, _ = io.ReadFull(client, make([]byte, 4))
			}()
			if _, err := io.ReadFull(routed, make([]byte, 2)); err != nil {
				t.Fatal(err)
			}
			if _, err := routed.Write([]byte("down")); err != nil {
				t.Fatal(err)
			}
			charges := map[TrafficOwner]int64{}
			var outbound int64
			for _, row := range *tracker.GetStats() {
				switch row.Resource {
				case "user":
					charges[TrafficOwner{ID: row.OwnerID, CreatedAt: row.OwnerCreated, LedgerID: row.LedgerID, Name: row.Tag}] += row.Traffic
				case "outbound":
					outbound += row.Traffic
				}
			}
			if len(charges) != test.wantOwners || charges[test.outer] != 6 || (test.wantOwners == 2 && charges[test.inner] != 6) || outbound != 6 {
				t.Fatalf("incorrect user or outbound accounting: %v, %d", charges, outbound)
			}
			if tracker.CloseByInboundUser("inner", "exit") != 1 || len(tracker.Sessions()) != 0 {
				t.Fatal("credential replacement left the detoured session active")
			}
		})
	}
}

func TestDrainFailedStatsKeepsLiveAgentCounters(t *testing.T) {
	tracker := NewSessionTracker()
	tracker.SetTrafficOwners(TrafficOwners{{"in", "alias"}: {LedgerID: "current", Name: "owner"}})
	client, stream := trackConn(t, tracker, "in", "alias")
	defer client.Close()
	defer stream.Close()
	go func() { _, _ = client.Write([]byte("ok")) }()
	if _, err := io.ReadFull(stream, make([]byte, 2)); err != nil {
		t.Fatal(err)
	}
	c := &Core{instance: &Box{sessionTracker: tracker}, orphanStats: []model.Stats{{Resource: "user", LedgerID: "retired", Traffic: 3}}}
	if rows := c.DrainFailedStats(); len(rows) != 1 || rows[0].LedgerID != "retired" || rows[0].Traffic != 3 {
		t.Fatal("failed startup charges were lost or mixed")
	}
	if len(c.DrainFailedStats()) != 0 {
		t.Fatal("failed startup billed twice")
	}
	rows, _ := tracker.GetTimedStats()
	for _, row := range *rows {
		if row.Resource == "user" && row.LedgerID == "current" && row.Traffic == 2 && row.UsageHistory != nil {
			return
		}
	}
	t.Fatal("live counters were consumed with a failed startup")
}
