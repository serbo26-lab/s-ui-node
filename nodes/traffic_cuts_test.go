package nodes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
)

const periodLedger = "11111111-1111-4111-8111-111111111111"

func TestTrafficCutAcrossNodesAfterOfflineReset(t *testing.T) {
	db, first, client := fixture(t)
	second := first
	second.Id = 2
	second.Name = "second"
	addFixtureAssignment(t, db, first.Id)
	addFixtureAssignment(t, db, second.Id)
	now := time.Now()
	key := clientTrafficID(client)
	client.UsageStartNS = now.Add(-time.Hour).UnixNano()
	client.Up, client.Down = 11, 12
	client.TotalUp, client.TotalDown = 3, 4
	requireNodeTestSuccess(t, db.Save(&client).Error)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req nodeagent.TrafficCutRequest
		if r.Method != http.MethodPost || r.URL.Path != "/v2/traffic-cuts" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Starts[key] != client.UsageStartNS || req.Process != periodLedger {
			t.Error("unexpected cut request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(nodeagent.TrafficCuts{Process: req.Process, Users: map[string]nodeagent.TrafficCut{key: {StartNS: client.UsageStartNS, Up: 20 << 30, Down: 80}}})
	}))
	defer server.Close()
	sample := &nodeagent.TrafficSample{Process: periodLedger, PeriodCuts: true, Users: map[string]nodeagent.UserTraffic{key: {Up: 25 << 30, Down: 100, At: now.Unix() - 10}}}
	ctx := context.WithValue(t.Context(), trafficConfigKey{}, TrafficConfig{Enabled: true, BucketSeconds: 60})
	for _, n := range []model.Node{first, second} {
		n.Address = server.URL
		requireNodeTestSuccess(t, db.Save(&n).Error)
		requireNodeTestSuccess(t, db.Create(&model.NodeClientTraffic{NodeId: n.Id, ClientId: client.Id, Ledger: periodLedger, Up: 1, Down: 2}).Error)
		for range 2 {
			requireNodeTestSuccess(t, reconcileClientTraffic(ctx, server.Client(), n, sample, now))
		}
		late := &nodeagent.TrafficSample{Process: periodLedger, PeriodCuts: true, Users: map[string]nodeagent.UserTraffic{key: {Up: 20 << 30, Down: 80, At: now.Unix() - 3601}}}
		requireNodeTestSuccess(t, reconcileClientTraffic(ctx, server.Client(), n, late, now))
	}
	var got model.Client
	requireNodeTestSuccess(t, db.First(&got, client.Id).Error)
	if calls.Load() != 2 || got.Up != 11+10<<30 || got.Down != 52 || got.TotalUp != 1+40<<30 || got.TotalDown != 160 || got.OnlineAt != now.Unix()-10 {
		t.Fatalf("calls=%d current=%d/%d closed=%d/%d last=%d", calls.Load(), got.Up, got.Down, got.TotalUp, got.TotalDown, got.OnlineAt)
	}
	var rows []model.Stats
	requireNodeTestSuccess(t, db.Where("resource = ? AND tag = ?", "node_user", client.Name).Find(&rows).Error)
	var totals [2]int64
	for _, row := range rows {
		if row.DateTime%60 != 0 {
			t.Fatal("misaligned chart interval")
		}
		if row.Direction {
			totals[0] += row.Traffic
		} else {
			totals[1] += row.Traffic
		}
	}
	if totals != [2]int64{2 * ((25 << 30) - 1), 196} {
		t.Fatalf("remote activity counted incorrectly across quota periods: %v", totals)
	}
}

func TestClientTrafficChartFollowsCursorCommit(t *testing.T) {
	db, n, c := fixture(t)
	addFixtureAssignment(t, db, n.Id)
	key := clientTrafficID(c)
	at := time.Now()
	sample := &nodeagent.TrafficSample{Process: periodLedger, Users: map[string]nodeagent.UserTraffic{key: {Down: 23}}}
	// Quota accounting continues when chart history is off.
	requireNodeTestSuccess(t, reconcileClientTraffic(t.Context(), nil, n, sample, at))
	ctx := context.WithValue(t.Context(), trafficConfigKey{}, TrafficConfig{Enabled: true, BucketSeconds: 60})
	sample.Users[key] = nodeagent.UserTraffic{Down: 43}
	requireNodeTestSuccess(t, db.Exec("CREATE TRIGGER reject_chart BEFORE INSERT ON stats BEGIN SELECT RAISE(ABORT, 'test'); END").Error)
	if reconcileClientTraffic(ctx, nil, n, sample, at) == nil {
		t.Fatal("expected chart write failure")
	}
	requireNodeTestSuccess(t, db.First(&c, c.Id).Error)
	if c.Down != 23 {
		t.Fatal("quota changed after a rollback")
	}
	requireNodeTestSuccess(t, db.Exec("DROP TRIGGER reject_chart").Error)
	for range 2 {
		requireNodeTestSuccess(t, reconcileClientTraffic(ctx, nil, n, sample, at))
	}
	requireNodeTestSuccess(t, db.First(&c, c.Id).Error)
	var rows []model.Stats
	requireNodeTestSuccess(t, db.Find(&rows).Error)
	if c.Down != 43 || len(rows) != 1 || rows[0].Tag != c.Name || rows[0].Direction || rows[0].Traffic != 20 {
		t.Fatalf("wrong quota or history after retry: %d, %+v", c.Down, rows)
	}
}

func TestMissingOrStaleCutDoesNotConsumeNewPeriod(t *testing.T) {
	db, node, c := fixture(t)
	addFixtureAssignment(t, db, node.Id)
	now := time.Now()
	key := clientTrafficID(c)
	c.UsageStartNS = now.Add(-time.Minute).UnixNano()
	c.AutoReset, c.ResetDays, c.NextReset = true, 1, now.Unix()-1
	requireNodeTestSuccess(t, db.Save(&c).Error)
	sample := &nodeagent.TrafficSample{Process: periodLedger, PeriodCuts: true, Users: map[string]nodeagent.UserTraffic{key: {Up: 25, At: now.Unix()}}}
	d := usageDelivery{started: now, pending: map[string]int64{}}
	requireNodeTestSuccess(t, d.store(db, node, sample))
	if len(d.pending) != 0 {
		t.Fatal("poll raced ahead of scheduled reset")
	}
	c.UsageStartNS, c.NextReset = time.Unix(c.NextReset, 0).UnixNano(), now.Unix()+86400
	requireNodeTestSuccess(t, db.Save(&c).Error)
	requireNodeTestSuccess(t, d.store(db, node, sample))
	if d.pending[key] != c.UsageStartNS {
		t.Fatal("missing cut request")
	}
	d.cuts = map[string]nodeagent.TrafficCut{key: {StartNS: c.UsageStartNS, Up: 20}}
	c.UsageStartNS = now.Add(time.Second).UnixNano()
	requireNodeTestSuccess(t, db.Save(&c).Error)
	requireNodeTestSuccess(t, d.store(db, node, sample))
	d.started = now.Add(2 * time.Second)
	sample.Users[key] = nodeagent.UserTraffic{Up: 25, At: d.started.Unix()}
	requireNodeTestSuccess(t, d.store(db, node, sample))
	var cursor model.NodeClientTraffic
	requireNodeTestSuccess(t, db.First(&cursor).Error)
	if cursor.Up != 0 || cursor.SettledNS != 0 {
		t.Fatal("stale or absent prefix advanced the cursor")
	}
	d.cuts[key] = nodeagent.TrafficCut{StartNS: c.UsageStartNS, Up: 25}
	requireNodeTestSuccess(t, d.store(db, node, sample))
	requireNodeTestSuccess(t, db.First(&c, c.Id).Error)
	if c.TotalUp != 25 || c.Up != 0 {
		t.Fatal("retry did not apply the latest reset")
	}
}

func TestLegacyAgentUnknownPrefixCountsOnlyInHistory(t *testing.T) {
	db, node, c := fixture(t)
	addFixtureAssignment(t, db, node.Id)
	now := time.Now()
	key := clientTrafficID(c)
	c.UsageStartNS = now.Add(-time.Hour).UnixNano()
	requireNodeTestSuccess(t, db.Save(&c).Error)
	for _, n := range []int64{25, 25, 30, 20} {
		sample := &nodeagent.TrafficSample{Process: periodLedger, Users: map[string]nodeagent.UserTraffic{key: {Up: n, At: now.Unix() - 15}}}
		requireNodeTestSuccess(t, recordClientTraffic(db, node, sample, now))
	}
	requireNodeTestSuccess(t, db.First(&c, c.Id).Error)
	if c.TotalUp != 25 || c.Up != 5 || c.OnlineAt != now.Unix()-15 {
		t.Fatalf("legacy period %d/%d last online %d", c.TotalUp, c.Up, c.OnlineAt)
	}
}

func TestTrafficReceiptAfterCommitOnly(t *testing.T) {
	db, n, c := fixture(t)
	addFixtureAssignment(t, db, n.Id)
	key := clientTrafficID(c)
	now := time.Now().Unix()
	c.AutoReset, c.ResetDays, c.NextReset = true, 1, now
	requireNodeTestSuccess(t, db.Save(&c).Error)
	const epoch = "accounting-test"
	receipt := strings.Repeat("a", 64)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/status" || r.Method != http.MethodGet {
			t.Error("unexpected auxiliary request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// 1. Scheduled reset pending. 2. First eligible commit. 3. Duplicate.
		call := calls.Add(1)
		want := ""
		if call == 3 {
			want = receipt
		}
		if r.Header.Get(nodeagent.TrafficReceiptHeader) != want {
			t.Errorf("incorrect receipt on poll %d", call)
		}
		sample := &nodeagent.TrafficSample{Process: periodLedger, PeriodCuts: true, Receipt: receipt, Users: map[string]nodeagent.UserTraffic{key: {Up: 7, At: now}}}
		_ = json.NewEncoder(w).Encode(nodeagent.StatusV2{Protocol: 2, NodeID: 1, Epoch: epoch, Traffic: sample})
	}))
	defer server.Close()
	n.Address, n.ControlEpoch = server.URL, epoch
	requireNodeTestSuccess(t, db.Save(&n).Error)
	control := &controlRoundTripper{lifetimeErr: t.Context().Err, transport: server.Client().Transport}
	client := &http.Client{Transport: control}
	for i := range 3 {
		_, err := getStatusV2(t.Context(), client, n)
		requireNodeTestSuccess(t, err)
		if i == 0 {
			requireNodeTestSuccess(t, db.Model(&c).Update("next_reset", now+86400).Error)
		}
	}
	requireNodeTestSuccess(t, db.First(&c, c.Id).Error)
	if c.Up != 7 || calls.Load() != 3 {
		t.Fatalf("usage %d, polls %d", c.Up, calls.Load())
	}
}

func TestTrafficPendingWriteDefersOnlyAffectedPeriod(t *testing.T) {
	db, node, c := fixture(t)
	addFixtureAssignment(t, db, node.Id)
	now := time.Now()
	key := clientTrafficID(c)
	c.UsageStartNS = now.Add(-time.Millisecond).UnixNano()
	requireNodeTestSuccess(t, db.Save(&c).Error)
	sample := &nodeagent.TrafficSample{Process: periodLedger, PeriodCuts: true, Users: map[string]nodeagent.UserTraffic{key: {Down: 5, At: now.Unix()}}, PendingSince: map[string]int64{key: c.UsageStartNS - 1}}
	d := usageDelivery{started: now, pending: map[string]int64{}, cuts: map[string]nodeagent.TrafficCut{key: {StartNS: c.UsageStartNS}}}
	requireNodeTestSuccess(t, d.store(db, node, sample))
	var count int64
	requireNodeTestSuccess(t, db.Model(&model.NodeClientTraffic{}).Count(&count).Error)
	if count != 0 || !d.deferred {
		t.Fatal("cursor settled before a pre-reset write returned")
	}
	sample.Users[key] = nodeagent.UserTraffic{Down: 1029, At: now.Unix()}
	sample.PendingSince[key] = c.UsageStartNS
	d.cuts[key] = nodeagent.TrafficCut{StartNS: c.UsageStartNS, Down: 1024}
	requireNodeTestSuccess(t, d.store(db, node, sample))
	requireNodeTestSuccess(t, d.store(db, node, sample))
	requireNodeTestSuccess(t, db.First(&c, c.Id).Error)
	if d.deferred || c.Down != 5 || c.TotalDown != 1024 {
		t.Fatalf("current=%d history=%d deferred=%v", c.Down, c.TotalDown, d.deferred)
	}
}
