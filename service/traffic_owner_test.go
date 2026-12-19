package service

import (
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/sagernet/sing-box/adapter"
)

// The core has no listeners. Deliver the authenticated metadata used by
// the HTTP proxy and drive its real session tracker with a memory pipe.
func meteredFlow(t *testing.T, tag, login string) func() {
	t.Helper()
	l, r := net.Pipe()
	conn := corePtr.GetInstance().SessionTracker().RoutedConnection(t.Context(), l, adapter.InboundContext{Inbound: tag, User: login}, nil, nil)
	t.Cleanup(func() { conn.Close(); r.Close() })
	return func() {
		t.Helper()
		go func() { _, _ = r.Write([]byte("payload")) }()
		_, err := io.ReadFull(conn, make([]byte, 7))
		requireNodeTestSuccess(t, err)
	}
}

func TestLocalTrafficFollowsLoginAndOwnerAcrossRenames(t *testing.T) {
	_, first := importedClientFixture(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, db.Create(&model.Inbound{Id: 8, Type: "http", Tag: "other", Enable: true, Options: json.RawMessage("{}")}).Error)
	second := createClient(t, db, &model.Client{Name: "separate-login", Config: first.Config, Inbounds: json.RawMessage("[8]"), Enable: true})
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	firstFlow := meteredFlow(t, "local", "separate-login")
	secondFlow := meteredFlow(t, "other", "separate-login")
	firstFlow()
	stats := &StatsService{}
	requireNodeTestSuccess(t, stats.SaveStats(true, 60))
	if reload(t, db, first.Id).Up != first.Up+7 || reload(t, db, second.Id).Up != 0 {
		t.Fatal("the matching subscription name on another inbound was billed")
	}
	firstFlow()
	requireNodeTestSuccess(t, db.Model(&first).Update("name", "renamed").Error)
	requireNodeTestSuccess(t, db.Model(&model.Inbound{}).Where("id=7").Update("tag", "new-tag").Error)
	replacement := createClient(t, db, &model.Client{Name: first.Name, Enable: true})
	var change localOwnerChange
	requireNodeTestSuccess(t, change.stage(db))
	change.finish(true)
	// The original open connection continues after a rename. A new connection
	// on the retired tag has no mapping and cannot fall back to another name.
	firstFlow()
	meteredFlow(t, "local", "separate-login")()
	meteredFlow(t, "new-tag", "separate-login")()
	secondFlow()
	requireNodeTestSuccess(t, stats.SaveStats(true, 60))
	if reload(t, db, first.Id).Up != first.Up+28 || reload(t, db, second.Id).Up != 7 || reload(t, db, replacement.Id).Up != 0 {
		t.Fatal("live or unrecognised session migrated to another client")
	}
	var chartTotal int64
	requireNodeTestSuccess(t, db.Model(&model.Stats{}).Select("SUM(traffic)").Where("resource='user' AND tag='renamed'").Scan(&chartTotal).Error)
	if chartTotal != 21 {
		t.Fatalf("renamed client chart = %d", chartTotal)
	}
}

func TestLocalAmbiguousAndDeletedOwnersNeverChargeSuccessors(t *testing.T) {
	_, first := importedClientFixture(t)
	db := database.GetDB()
	second := createClient(t, db, &model.Client{Name: "separate-login", Config: first.Config, Inbounds: first.Inbounds, Enable: true})
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	meteredFlow(t, "local", "separate-login")()
	stats := &StatsService{}
	requireNodeTestSuccess(t, stats.SaveStats(true, 60))
	if reload(t, db, first.Id).Up != first.Up || reload(t, db, second.Id).Up != 0 {
		t.Fatal("ambiguous login was guessed")
	}
	requireNodeTestSuccess(t, db.Delete(second).Error)
	var change localOwnerChange
	requireNodeTestSuccess(t, change.stage(db))
	change.finish(true)
	flow := meteredFlow(t, "local", "separate-login")
	flow()
	requireNodeTestSuccess(t, db.Delete(&first).Error)
	successor := createClient(t, db, &model.Client{Id: first.Id, CreatedAt: first.CreatedAt + 1, Name: first.Name, Enable: true, Config: first.Config, Inbounds: first.Inbounds})
	requireNodeTestSuccess(t, change.stage(db))
	change.finish(true)
	flow()
	requireNodeTestSuccess(t, stats.SaveStats(true, 60))
	if reload(t, db, successor.Id).Up != 0 {
		t.Fatal("final usage was billed to the new owner")
	}
	meteredFlow(t, "local", "separate-login")()
	requireNodeTestSuccess(t, stats.SaveStats(true, 60))
	if reload(t, db, successor.Id).Up != 7 {
		t.Fatal("new flow failed to bind to the successor")
	}
}

func TestStagedLoginMappingDoesNotGuessPendingChanges(t *testing.T) {
	_, first := importedClientFixture(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	requireNodeTestSuccess(t, db.Model(&first).Update("config", json.RawMessage(`{"http":{"username":"next"}}`)).Error)
	var change localOwnerChange
	requireNodeTestSuccess(t, change.stage(db))
	for _, login := range []string{"next", "separate-login"} {
		meteredFlow(t, "local", login)
		if len(corePtr.GetInstance().SessionTracker().Sessions()) != 0 {
			t.Fatal("connection survived a pending owner change")
		}
	}
	change.finish(false)
	meteredFlow(t, "local", "separate-login")()
	requireNodeTestSuccess(t, (&StatsService{}).SaveStats(false, 60))
	if reload(t, db, first.Id).Up != first.Up+7 {
		t.Fatal("temporary mapping survived a rejected save")
	}
}

func TestMergeStatsDoesNotMixOwners(t *testing.T) {
	a := model.Stats{Resource: "user", Tag: "same", OwnerID: 1, OwnerCreated: 123, Traffic: 4, DateTime: 12}
	b := a
	b.OwnerCreated++
	c := a
	c.OwnerID++
	retry := a
	retry.DateTime++
	got := mergeStats([]model.Stats{a, b, c, retry})
	if len(got) != 3 || got[0].Traffic != 8 || got[0].DateTime != 13 {
		t.Fatalf("mixed pending owners: %+v", got)
	}
}

func TestLocalTrafficRetriesFailedCommitWithoutCrossingOwners(t *testing.T) {
	_, first := importedClientFixture(t)
	db := database.GetDB()
	pool, err := db.DB()
	requireNodeTestSuccess(t, err)
	pool.SetMaxOpenConns(1)
	for _, statement := range []string{
		"PRAGMA foreign_keys = ON",
		"CREATE TABLE commit_parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE commit_child (parent_id INTEGER REFERENCES commit_parent(id) DEFERRABLE INITIALLY DEFERRED)",
		"CREATE TRIGGER defer_stats_failure AFTER UPDATE OF up ON clients BEGIN INSERT INTO commit_child(parent_id) VALUES (999); END",
	} {
		requireNodeTestSuccess(t, db.Exec(statement).Error)
	}
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	stats := &StatsService{}
	meteredFlow(t, "local", "separate-login")()
	if err := stats.SaveStats(true, 60); err == nil {
		t.Fatal("late constraint failure reported as a successful flush")
	}
	if got := reload(t, db, first.Id); got.Up != first.Up {
		t.Fatal("uncommitted charge survived")
	}
	requireNodeTestSuccess(t, db.Exec("DROP TRIGGER defer_stats_failure").Error)
	requireNodeTestSuccess(t, db.Model(&first).Update("name", "renamed").Error)
	successor := createClient(t, db, &model.Client{Name: first.Name})
	requireNodeTestSuccess(t, stats.SaveStats(true, 60))
	requireNodeTestSuccess(t, stats.SaveStats(true, 60))
	if reload(t, db, first.Id).Up != first.Up+7 || reload(t, db, successor.Id).Up != 0 {
		t.Fatal("retry lost, duplicated, or moved a charge")
	}
}

func TestLocalTrafficAvoidsDBOnDataPathAndDrainsAtStop(t *testing.T) {
	s, first := importedClientFixture(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	pool, err := db.DB()
	requireNodeTestSuccess(t, err)
	pool.SetMaxOpenConns(1)
	// Reserve the only SQLite connection. WaitCount records any attempt by
	// the auth/transport path to use it. A timeout only releases the fixture.
	reserved, err := pool.Conn(t.Context())
	requireNodeTestSuccess(t, err)
	timed := time.AfterFunc(5*time.Second, func() { reserved.Close() })
	defer timed.Stop()
	before := pool.Stats().WaitCount
	flow := meteredFlow(t, "local", "separate-login")
	for range 30 {
		flow()
	}
	if pool.Stats().WaitCount != before {
		t.Fatal("data path requested a SQL connection")
	}
	requireNodeTestSuccess(t, reserved.Close())
	requireNodeTestSuccess(t, s.StopCore())
	requireNodeTestSuccess(t, (&StatsService{}).SaveStats(false, 60))
	if reload(t, db, first.Id).Up != first.Up+210 {
		t.Fatal("final usage lost or repeated on clean shutdown")
	}
}

func TestLocalInvalidInboundEditLeavesSessionsAndLinksIntact(t *testing.T) {
	s, first := importedClientFixture(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, db.Model(&first).Update("links", json.RawMessage("[null]")).Error)
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	flow := meteredFlow(t, "local", "separate-login")
	flow()
	body := json.RawMessage(`{"id":7,"tag":"local","type":"http","enable":false,"listen_port":8080}`)
	if _, err := s.Save("inbounds", "edit", body, "", "admin", "example.test", ""); err == nil {
		t.Fatal("broken link accepted")
	}
	if !corePtr.IsRunning() || len(corePtr.GetInstance().SessionTracker().Sessions()) != 1 {
		t.Fatal("validation failure disrupted the existing connection")
	}
	flow()
	requireNodeTestSuccess(t, (&StatsService{}).SaveStats(false, 60))
	client := reload(t, db, first.Id)
	if client.Up != first.Up+14 || string(client.Links) != "[null]" || !inboundEnabled(t, "local") {
		t.Fatal("invalid edit altered the listener, links, or usage")
	}
}

func TestLocalRollbackDoesNotKeepUncommittedRuntime(t *testing.T) {
	s := lifecycleService(t)
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	tx := database.GetDB().Begin()
	requireNodeTestSuccess(t, tx.Error)
	requireNodeTestSuccess(t, tx.Create(&model.Client{Name: "uncommitted"}).Error)
	var change localOwnerChange
	requireNodeTestSuccess(t, change.stage(tx))
	change.modified()
	objects := []string{"clients"}
	var restart json.RawMessage
	var err error = io.ErrUnexpectedEOF
	lifecycleMu.Lock()
	s.finishSave(tx, &objects, &err, &restart, &change, nil)
	lifecycleMu.Unlock()
	var n int64
	requireNodeTestSuccess(t, database.GetDB().Model(&model.Client{}).Count(&n).Error)
	if corePtr.IsRunning() || n != 0 || err != io.ErrUnexpectedEOF {
		t.Fatal("rollback retained an uncommitted listener or user")
	}
}
