package service

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestLocalUsageAtReset(t *testing.T) {
	for _, action := range []string{"all", "scheduled", "edit", "editbulk"} {
		t.Run(action, func(t *testing.T) {
			s, before := importedClientFixture(t)
			db := database.GetDB()
			requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
			defer corePtr.Stop()
			flow := meteredFlow(t, "local", "separate-login")
			wantPast, wantCurrent := int64(75), int64(7)
			if action == "scheduled" {
				// The accounting boundary precedes both writes, even though
				// the maintenance job runs between them.
				requireNodeTestSuccess(t, db.Model(&before).Updates(map[string]any{"delay_start": false, "next_reset": time.Now().Unix() - 10}).Error)
				wantPast, wantCurrent = 68, 14
			}
			flow()
			var err error
			switch action {
			case "all":
				_, err = s.ClientService.ResetAllClientsTraffic()
			case "scheduled":
				_, err = s.ClientService.DepleteClients()
			case "edit":
				before.Up, before.Down = 0, 0
				body, encodeErr := json.Marshal(before)
				requireNodeTestSuccess(t, encodeErr)
				_, err = s.Save("clients", action, body, "", "operator", "example.test", "")
			case "editbulk":
				_, err = s.Save("clients", action, []byte(`[{"id":1,"up":0,"down":0}]`), "", "operator", "example.test", "")
			}
			requireNodeTestSuccess(t, err)
			flow()
			requireNodeTestSuccess(t, (&StatsService{}).SaveStats(true, 60))
			got := reload(t, db, before.Id)
			if got.TotalUp != wantPast || got.TotalDown != 112 || got.Up != wantCurrent || got.Down != 0 {
				t.Fatalf("want past %d/112 and current %d/0, got %d/%d and %d/%d", wantPast, wantCurrent, got.TotalUp, got.TotalDown, got.Up, got.Down)
			}
			var chart int64
			requireNodeTestSuccess(t, db.Model(&model.Stats{}).Select("SUM(traffic)").Where("resource='user' AND tag=?", before.Name).Scan(&chart).Error)
			if chart != 14 {
				t.Fatalf("chart recorded %d bytes, want 14", chart)
			}
		})
	}
}

func TestLocalUsageResetRetriesFailedSample(t *testing.T) {
	s, before := importedClientFixture(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	meteredFlow(t, "local", "separate-login")()
	requireNodeTestSuccess(t, db.Exec("CREATE TRIGGER reject_sample BEFORE UPDATE OF online_at ON clients BEGIN SELECT RAISE(ABORT, 'sample unavailable'); END").Error)
	if _, err := s.ClientService.ResetAllClientsTraffic(); err == nil {
		t.Fatal("reset succeeded without committing pending usage")
	}
	if got := reload(t, db, before.Id); got.Up != before.Up || got.TotalUp != before.TotalUp {
		t.Fatal("failed reset moved usage")
	}
	requireNodeTestSuccess(t, db.Exec("DROP TRIGGER reject_sample").Error)
	_, err := s.ClientService.ResetAllClientsTraffic()
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, (&StatsService{}).SaveStats(true, 60))
	if got := reload(t, db, before.Id); got.Up != 0 || got.TotalUp != before.TotalUp+before.Up+7 {
		t.Fatal("pending bytes lost, repeated or charged to next period")
	}
}

func TestLocalUsageResetRespectsConditionalRevision(t *testing.T) {
	s, before := importedClientFixture(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	view, err := s.ReadClientForSave(before.Id)
	requireNodeTestSuccess(t, err)
	flow := meteredFlow(t, "local", "separate-login")
	flow()
	reset := func(revision string) error {
		_, err := s.SaveClientIfCurrent(before.Id, revision, "editbulk", []byte(`[{"id":1,"up":0,"down":0}]`), "operator", "example.test")
		return err
	}
	if err := reset(view.Revision); !errors.Is(err, ErrClientRevision) {
		t.Fatalf("expected a stale usage revision, got %v", err)
	}
	fresh, err := s.ReadClientForSave(before.Id)
	requireNodeTestSuccess(t, err)
	if fresh.Client.Up != before.Up+7 || fresh.Client.TotalUp != before.TotalUp {
		t.Fatal("failed condition moved the reset boundary")
	}
	requireNodeTestSuccess(t, reset(fresh.Revision))
	if got := reload(t, db, before.Id); got.Up != 0 || got.TotalUp != before.TotalUp+before.Up+7 {
		t.Fatal("unexpected usage after re-reading the client")
	}
	stats := StatsService{}
	requireNodeTestSuccess(t, stats.SaveStats(true, 60))
	active, err := stats.GetOnlines()
	requireNodeTestSuccess(t, err)
	if !slices.Equal(active.User, []string{before.Name}) {
		t.Fatal("extra sample hid activity from the periodic online list")
	}
	requireNodeTestSuccess(t, stats.SaveStats(true, 60))
	active, err = stats.GetOnlines()
	requireNodeTestSuccess(t, err)
	if len(active.User) != 0 {
		t.Fatal("extra sample outlived its interval")
	}
}

func TestLocalUsageResetIntent(t *testing.T) {
	for _, test := range []struct {
		action, data string
		reset        bool
	}{
		{"edit", `{"id":1,"preserveTraffic":true}`, false},
		{"edit", `{"id":1,"up":1}`, false},
		{"edit", `{"id":1}`, true},
		{"editbulk", `[{"id":1,"remark":"label"}]`, false},
		{"editbulk", `[{"id":1,"preserveTraffic":true,"up":0,"down":0}]`, false},
		{"editbulk", `[{"id":1,"up":0,"down":1}]`, false},
		{"editbulk", `[{"id":1,"up":4},{"id":2,"down":0}]`, true},
		{"editbulk", `[{"id":1,"up":0}]`, true},
		{"editbulk", `[`, false},
		{"del", `1`, false},
	} {
		r := configSave{object: "clients", action: test.action, data: json.RawMessage(test.data)}
		if r.resetsLocalUsage() != test.reset {
			t.Errorf("unexpected reset intent for %s %s", test.action, test.data)
		}
	}
}
