package nodes

import (
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

func TestNodeChartBatchRetryAndRollover(t *testing.T) {
	db, n, c := fixture(t)
	addFixtureAssignment(t, db, n.Id)
	sample := &nodeagent.TrafficSample{Process: periodLedger}
	deliver := func(at, up, down int64) {
		t.Helper()
		d := usageDelivery{started: time.Unix(at, 0), traffic: TrafficConfig{Enabled: true, BucketSeconds: 600}}
		sample.Users = map[string]nodeagent.UserTraffic{clientTrafficID(c): {Up: up, Down: down}}
		requireNodeTestSuccess(t, d.store(db, n, sample))
	}
	check := func(want ...int64) {
		t.Helper()
		var rows []model.Stats
		requireNodeTestSuccess(t, db.Order("date_time, direction DESC").Find(&rows).Error)
		if len(rows) != len(want) {
			t.Fatalf("expected %d chart rows, got %+v", len(want), rows)
		}
		for i, row := range rows {
			if row.Resource != "node_user" || row.Tag != c.Name || row.DateTime != 3600+int64(i/2)*600 || row.Traffic != want[i] {
				t.Fatalf("unexpected chart row %+v", row)
			}
		}
	}
	deliver(3605, 12, 3)
	deliver(3610, 20, 6)
	deliver(3615, 20, 6)
	deliver(3620, 13, 5)
	check()
	requireNodeTestSuccess(t, db.Exec("CREATE TRIGGER reject_chart BEFORE INSERT ON stats WHEN NEW.direction=0 BEGIN SELECT RAISE(ABORT, 'test'); END").Error)
	if db.Transaction(database.FlushNodeCharts) == nil {
		t.Fatal("expected second insert to fail")
	}
	check()
	requireNodeTestSuccess(t, db.Exec("DROP TRIGGER reject_chart").Error)
	requireNodeTestSuccess(t, db.Transaction(database.FlushNodeCharts))
	requireNodeTestSuccess(t, db.Transaction(database.FlushNodeCharts))
	check(20, 6)
	deliver(4199, 21, 16)
	deliver(4200, 32, 29)
	check(21, 16)
	requireNodeTestSuccess(t, db.Transaction(func(tx *gorm.DB) error {
		return DeleteClientAssignments(tx, []uint{c.Id})
	}))
	check(21, 16, 11, 13)
}

func TestNodeChartDisableKeepsAccountingAndAvoidsReplay(t *testing.T) {
	db, n, c := fixture(t)
	addFixtureAssignment(t, db, n.Id)
	requireNodeTestSuccess(t, db.Create(&model.Setting{Key: "trafficAge", Value: "0"}).Error)
	for i, total := range []int64{30, 50, 51} {
		if i == 2 {
			requireNodeTestSuccess(t, db.Model(&model.Setting{}).Where("key = ?", "trafficAge").Update("value", "30").Error)
		}
		at := time.Unix(3605+int64(i)*5, 0)
		// First a stale controller, then a controller restarted while disabled.
		d := usageDelivery{started: at, traffic: TrafficConfig{Enabled: i != 1, BucketSeconds: 600}}
		sample := &nodeagent.TrafficSample{Process: periodLedger, Up: total, Users: map[string]nodeagent.UserTraffic{clientTrafficID(c): {Up: total}}}
		requireNodeTestSuccess(t, d.store(db, n, sample))
		interval := int64(600)
		if i == 1 {
			interval = 0
		}
		requireNodeTestSuccess(t, recordNodeTraffic(db, n, sample, at, interval))
		requireNodeTestSuccess(t, db.Transaction(database.FlushNodeCharts))
	}
	var rows []model.Stats
	requireNodeTestSuccess(t, db.Order("resource").Find(&rows).Error)
	if len(rows) != 2 || rows[0].Resource != "node" || rows[1].Resource != "node_user" || rows[0].Traffic != 1 || rows[1].Traffic != 1 {
		t.Fatalf("disabled traffic was replayed: %+v", rows)
	}
	requireNodeTestSuccess(t, db.First(&c, c.Id).Error)
	if c.Up != 51 {
		t.Fatalf("quota charged %d, want 51", c.Up)
	}
}
