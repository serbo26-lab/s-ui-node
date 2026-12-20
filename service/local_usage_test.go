package service

import (
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/sagernet/sing-box/adapter"
)

func TestLocalUsageLateJobAfterStatisticsRetry(t *testing.T) {
	s, card := importedClientFixture(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	start := time.Now().Unix() - 10
	requireNodeTestSuccess(t, db.Model(&card).Updates(map[string]any{"delay_start": false, "next_reset": start}).Error)
	flow := meteredFlow(t, "local", "separate-login")
	flow()
	stats := StatsService{}
	// Abort the transaction after the client UPDATE. The chart and quota
	// must either both commit or both be retried, with the original timing.
	requireNodeTestSuccess(t, db.Exec("CREATE TRIGGER stop_chart BEFORE INSERT ON stats BEGIN SELECT RAISE(ABORT, 'chart unavailable'); END").Error)
	if stats.SaveStats(true, 60) == nil {
		t.Fatal("failed chart insert unexpectedly committed")
	}
	got := reload(t, db, card.Id)
	if got.UsageStartNS != 0 || got.Up != card.Up || got.TotalUp != card.TotalUp {
		t.Fatal("failed statistics write advanced the period")
	}
	requireNodeTestSuccess(t, db.Exec("DROP TRIGGER stop_chart").Error)
	flow()
	requireNodeTestSuccess(t, stats.SaveStats(true, 60))
	got = reload(t, db, card.Id)
	if got.Up != 14 || got.TotalUp != 68 || got.TotalDown != 112 || got.NextReset != start || got.UsageStartNS != time.Unix(start, 0).UnixNano() {
		t.Fatal("retried statistics lost the scheduled boundary")
	}
	flow()
	for range 2 {
		_, err := s.ClientService.DepleteClients()
		requireNodeTestSuccess(t, err)
	}
	got = reload(t, db, card.Id)
	var chart int64
	requireNodeTestSuccess(t, db.Model(&model.Stats{}).Select("SUM(traffic)").Where("resource='user' AND tag=?", card.Name).Scan(&chart).Error)
	if got.Up != 21 || got.TotalUp != 68 || got.TotalDown != 112 || got.NextReset <= start || chart != 21 {
		t.Fatalf("duplicate reset or missing usage: past %d/%d current %d chart %d", got.TotalUp, got.TotalDown, got.Up, chart)
	}
}

func TestLocalUsageCrossingRetryDirections(t *testing.T) {
	const due int64 = 2_000_000_000
	start := time.Unix(due, 0).UnixNano()
	owner := core.TrafficOwner{ID: 1, Name: "test"}
	// The first drain only saw downloads, the second both directions.
	before := model.UsageHistory{{First: start - 1, Last: start - 1, Down: 20}}
	after := model.UsageHistory{{First: start, Last: start, Up: 5}, {First: start + 1, Last: start + 1, Down: 9}}
	base := model.Stats{Resource: "user", OwnerID: owner.ID, Tag: owner.Name, Traffic: 20, UsageHistory: &before}
	upload, download := base, base
	upload.Direction, upload.Traffic, upload.UsageHistory = true, 5, &after
	download.Traffic, download.UsageHistory = 9, nil
	batch := mergeStats([]model.Stats{base, upload, download})
	card := model.Client{Up: 1, Down: 2, AutoReset: true, ResetDays: 1, NextReset: due - 2*86400}
	for range 2 {
		usage := aggregateTraffic(batch, &onlines{})[owner]
		update := map[string]any{}
		if usage.localCharges(card, due+10, update) || update["usage_start_ns"] != start || update["up"] != int64(5) || update["down"] != int64(9) || update["total_up"] != int64(1) || update["total_down"] != int64(22) {
			t.Fatalf("lost timed rows: %v", update)
		}
	}
}

func TestLocalUsageLateSampleAfterManualReset(t *testing.T) {
	const due int64 = 2_000_000_000
	start := time.Unix(due+2, 0).UnixNano()
	card := model.Client{Up: 11, Down: 9, UsageStartNS: start, AutoReset: true, NextReset: due, ResetDays: 1}
	history := model.UsageHistory{{First: start - 1, Last: start - 1, Down: 12}, {First: start, Last: start, Up: 16}, {First: start - 1, Last: start + 1, Up: 8}}
	usage := clientUsage{up: 24, down: 12, history: &history}
	update := map[string]any{}
	if !usage.localCharges(card, due+3, update) || update["usage_start_ns"] != nil || update["up"] != int64(27) || update["down"] != int64(9) || update["total_up"] != int64(8) || update["total_down"] != int64(12) {
		t.Fatalf("manual reset or uncertain window was overwritten: %v", update)
	}
}

type delayedLocalWrite struct {
	net.Conn
	release chan struct{}
}

func (c *delayedLocalWrite) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	<-c.release
	return n, err
}

func TestLocalUsageWriteCompletesAfterManualReset(t *testing.T) {
	s, card := importedClientFixture(t)
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	output, peer := net.Pipe()
	defer peer.Close()
	requireNodeTestSuccess(t, peer.SetDeadline(time.Now().Add(5*time.Second)))
	gate := &delayedLocalWrite{output, make(chan struct{})}
	release := sync.OnceFunc(func() { close(gate.release) })
	defer release()
	conn := currentTracker().RoutedConnection(t.Context(), gate, adapter.InboundContext{Inbound: "local", User: "separate-login"}, nil, nil)
	defer conn.Close()
	send := func(n int) <-chan error {
		done := make(chan error, 1)
		go func() { _, err := conn.Write(make([]byte, n)); done <- err }()
		_, err := io.ReadFull(peer, make([]byte, n))
		requireNodeTestSuccess(t, err)
		return done
	}
	first := send(20)
	_, err := s.ClientService.ResetAllClientsTraffic()
	requireNodeTestSuccess(t, err)
	release()
	requireNodeTestSuccess(t, <-first)
	requireNodeTestSuccess(t, <-send(5))
	requireNodeTestSuccess(t, (&StatsService{}).SaveStats(false, 60))
	got := reload(t, database.GetDB(), card.Id)
	if got.TotalDown != card.TotalDown+card.Down+20 || got.Down != 5 {
		t.Fatalf("delayed write charged to the wrong period: %d/%d", got.TotalDown, got.Down)
	}
}

func TestLocalUsageEarlyRollRefreshesExhaustedAccess(t *testing.T) {
	for _, tc := range []struct {
		name      string
		enabled   bool
		volume    int64
		available bool
	}{
		{name: "exhausted", enabled: true, volume: 46, available: true},
		{name: "manual pause", volume: 46},
		{name: "new quota already reached", enabled: true, volume: 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, card := importedClientFixture(t)
			db := database.GetDB()
			requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
			defer corePtr.Stop()
			flow := meteredFlow(t, "local", "separate-login")
			requireNodeTestSuccess(t, db.Model(&card).Updates(map[string]any{
				"delay_start": false, "next_reset": time.Now().Unix() - 10, "volume": tc.volume, "enable": tc.enabled,
			}).Error)
			flow()
			requireNodeTestSuccess(t, (&StatsService{}).SaveStats(false, 60))
			ids, err := s.ClientService.DepleteClients()
			requireNodeTestSuccess(t, err)
			got := reload(t, db, card.Id)
			if got.HasAccessAt(time.Now().Unix()) != tc.available || got.Up != 7 {
				t.Fatalf("access=%t usage=%d", got.Enable, got.Up)
			}
			if tc.available && (len(ids) != 1 || ids[0] != 7 || got.NodeGeneration != card.NodeGeneration+1) {
				t.Fatalf("already filtered access was not refreshed: inbounds=%d generation=%d", len(ids), got.NodeGeneration)
			}
			if !tc.enabled && (got.Enable || got.QuotaPaused || got.NodeGeneration != card.NodeGeneration) {
				t.Fatal("traffic changed a manual pause")
			}
		})
	}
}
