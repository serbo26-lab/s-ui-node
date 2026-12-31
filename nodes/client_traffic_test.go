package nodes

import (
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

func recordClientTraffic(db *gorm.DB, node model.Node, sample *nodeagent.TrafficSample, observed time.Time) error {
	return newUsageDelivery(observed, TrafficConfig{}).store(db, node, sample)
}

func TestClientQuotaSumsConcurrentNodesAndLocalTrafficWithoutReplay(t *testing.T) {
	db, first, client := fixture(t)
	first.AssignmentMode = model.NodeAssignmentWhole
	if err := db.Save(&first).Error; err != nil {
		t.Fatal(err)
	}
	second := first
	second.Id = 2
	if err := db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	for _, n := range []model.Node{first, second} {
		if err := db.Create(&model.ClientNode{NodeId: n.Id, ClientId: client.Id, Active: true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	client.Up, client.Down = 10, 20 // Traffic already charged by local S-UI.
	if err := db.Save(&client).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Second)
	key := clientTrafficID(client)
	a := &nodeagent.TrafficSample{Process: "11111111-1111-4111-8111-111111111111", Users: map[string]nodeagent.UserTraffic{key: {Up: 100, Down: 200, At: now.Unix()}}}
	b := &nodeagent.TrafficSample{Process: "22222222-2222-4222-8222-222222222222", Users: map[string]nodeagent.UserTraffic{key: {Up: 300, Down: 400, At: now.Unix()}}}
	repeatConcurrentSamples(t, db, []model.Node{first, second}, []*nodeagent.TrafficSample{a, b}, now)
	if err := db.First(&client, client.Id).Error; err != nil {
		t.Fatal(err)
	}
	if client.Up != 410 || client.Down != 620 || client.OnlineAt != now.Unix() {
		t.Fatalf("wrong combined usage: %+v", client)
	}
	// A late, smaller sample cannot roll the cursor back and be charged twice.
	a.Users[key] = nodeagent.UserTraffic{Up: 90, Down: 190}
	if err := recordClientTraffic(db, first, a, now); err != nil {
		t.Fatal(err)
	}
	a.Users[key] = nodeagent.UserTraffic{Up: 100, Down: 200}
	if err := recordClientTraffic(db, first, a, now); err != nil {
		t.Fatal(err)
	}
	// Resetting the quota preserves both node cursors, including after reconnect.
	if err := db.Model(&client).Updates(map[string]any{"up": 0, "down": 0}).Error; err != nil {
		t.Fatal(err)
	}
	if err := recordClientTraffic(db, first, a, now); err != nil {
		t.Fatal(err)
	}
	a.Users[key] = nodeagent.UserTraffic{Up: 110, Down: 230}
	if err := recordClientTraffic(db, first, a, now); err != nil {
		t.Fatal(err)
	}
	db.First(&client, client.Id)
	if client.Up != 10 || client.Down != 30 {
		t.Fatal("reset replayed previously charged bytes", client.Up, client.Down)
	}
}

func repeatConcurrentSamples(t *testing.T, db *gorm.DB, nodes []model.Node, samples []*nodeagent.TrafficSample, now time.Time) {
	t.Helper()
	var work sync.WaitGroup
	for range 8 {
		for i, sample := range samples {
			work.Add(1)
			go func() {
				defer work.Done()
				if err := recordClientTraffic(db, nodes[i], sample, now); err != nil {
					t.Error(err)
				}
			}()
		}
	}
	work.Wait()
}

func TestClientTrafficRejectsForeignAndStaleNodeIdentities(t *testing.T) {
	db, n, client := fixture(t)
	n.AssignmentMode = model.NodeAssignmentWhole
	n.ManagementGeneration = 2
	db.Save(&n)
	db.Create(&model.ClientNode{NodeId: n.Id, ClientId: client.Id, Active: false})
	other := model.Client{Name: "unassigned"}
	db.Create(&other)
	s := &nodeagent.TrafficSample{Process: "11111111-1111-4111-8111-111111111111", Users: map[string]nodeagent.UserTraffic{
		clientTrafficID(client): {Up: 100, Down: 200}, clientTrafficID(other): {Up: 1000, Down: 2000},
	}}
	stale := n
	stale.ManagementGeneration--
	if err := recordClientTraffic(db, stale, s, time.Now()); err != nil {
		t.Fatal(err)
	}
	db.First(&client, client.Id)
	if client.Up != 0 {
		t.Fatal("stale node charged usage")
	}
	if err := recordClientTraffic(db, n, s, time.Now()); err != nil {
		t.Fatal(err)
	}
	db.First(&client, client.Id)
	db.First(&other, other.Id)
	if client.Up != 100 || client.Down != 200 || other.Up != 0 {
		t.Fatal("wrong final revoked or foreign usage")
	}
	s.Process = "not-a-ledger"
	s.Users[clientTrafficID(client)] = nodeagent.UserTraffic{Up: 500, Down: 500}
	if err := recordClientTraffic(db, n, s, time.Now()); err != nil {
		t.Fatal(err)
	}
	db.First(&client, client.Id)
	if client.Up != 100 {
		t.Fatal("invalid ledger charged usage")
	}
}

func TestClientTrafficRollbackDoesNotConsumeTheCursor(t *testing.T) {
	db, n, client := fixture(t)
	addFixtureAssignment(t, db, n.Id)
	sample := &nodeagent.TrafficSample{Process: "11111111-1111-4111-8111-111111111111", Users: map[string]nodeagent.UserTraffic{clientTrafficID(client): {Up: 100, Down: 200}}}
	callback := "fixture-reject-client-usage"
	if err := db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "clients" {
			tx.AddError(errors.New("fixture database failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	err := recordClientTraffic(db, n, sample, time.Now())
	db.Callback().Update().Remove(callback)
	if err == nil {
		t.Fatal("injected database error was ignored")
	}
	var count int64
	db.Model(&model.NodeClientTraffic{}).Count(&count)
	if count != 0 {
		t.Fatal("failed client update consumed the traffic cursor")
	}
	if err := recordClientTraffic(db, n, sample, time.Now()); err != nil {
		t.Fatal(err)
	}
	db.First(&client, client.Id)
	if client.Up != 100 || client.Down != 200 {
		t.Fatal("retry did not charge exactly once", client.Up, client.Down)
	}
}

func TestNullableImportedTraffic(t *testing.T) {
	db, node, client := fixture(t)
	addFixtureAssignment(t, db, node.Id)
	requireNodeTestSuccess(t, db.Model(&client).Updates(map[string]any{"up": nil, "down": nil, "volume": 300}).Error)
	stamp := time.Now()
	sample := &nodeagent.TrafficSample{Process: "11111111-1111-4111-8111-111111111111", Users: map[string]nodeagent.UserTraffic{clientTrafficID(client): {Up: 100, Down: 200, At: stamp.Unix()}}}
	for i := 0; i < 2; i++ {
		requireNodeTestSuccess(t, recordClientTraffic(db, node, sample, stamp))
	}
	var stored model.Client
	requireNodeTestSuccess(t, db.First(&stored, client.Id).Error)
	if stored.Up != 100 || stored.Down != 200 || stored.HasAccessAt(stamp.Unix()) {
		t.Fatalf("NULL counters consumed sample without billing: up=%d down=%d access=%v online_at=%d", stored.Up, stored.Down, stored.HasAccessAt(stamp.Unix()), stored.OnlineAt)
	}
}

func TestClientTrafficBoundsAndNegativeSample(t *testing.T) {
	db, node, c := fixture(t)
	addFixtureAssignment(t, db, node.Id)
	requireNodeTestSuccess(t, db.Model(&c).Updates(map[string]any{"volume": int64(math.MaxInt64), "up": int64(math.MaxInt64 - 1), "down": 0}).Error)
	at := time.Now()
	apply := func(up, down int64) {
		r := &nodeagent.TrafficSample{Process: "11111111-1111-4111-8111-111111111111", Users: map[string]nodeagent.UserTraffic{clientTrafficID(c): {Up: up, Down: down, At: at.Unix()}}}
		requireNodeTestSuccess(t, recordClientTraffic(db, node, r, at))
	}
	apply(-10, 2)
	apply(7, 4)
	apply(7, 4)
	var got model.Client
	requireNodeTestSuccess(t, db.First(&got, c.Id).Error)
	if got.Up != math.MaxInt64 || got.Down != 4 || !got.QuotaReached() {
		t.Fatalf("bad usage %d/%d", got.Up, got.Down)
	}
}
