package service

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestNodeIntervalIndependentAndHistoryCleared(t *testing.T) {
	db := settingTestDB(t)
	s := SettingService{}
	check := func(expected int64) {
		t.Helper()
		local, err := s.GetStatsBucketSeconds()
		requireNodeTestSuccess(t, err)
		remote, err := s.GetNodeStatsBucketSeconds()
		requireNodeTestSuccess(t, err)
		if local != 60 || remote != expected {
			t.Fatalf("intervals local=%d node=%d, want 60/%d", local, remote, expected)
		}
	}
	check(600)
	settings, err := s.GetAllSetting()
	requireNodeTestSuccess(t, err)
	if (*settings)[nodeIntervalKey] != "600" {
		t.Fatal("node interval default missing in settings")
	}
	for _, value := range []string{"1", "86400", "120", "", "1.5", "-1", "1e2", "0", "0120", "86401", "2147483648"} {
		payload, err := json.Marshal(map[string]string{nodeIntervalKey: value})
		requireNodeTestSuccess(t, err)
		err = s.Save(db, payload)
		if (err == nil) != (value == "1" || value == "86400" || value == "120") {
			t.Fatalf("interval %q: %v", value, err)
		}
	}
	check(120)
	cursor := model.NodeClientTraffic{NodeId: 1, ClientId: 1, Ledger: "ledger", Up: 17, Down: 5, ChartAt: 600, ChartTag: "local", ChartUp: 7, ChartDown: 4}
	requireNodeTestSuccess(t, db.Create(&cursor).Error)
	requireNodeTestSuccess(t, s.Save(db, []byte(`{"trafficAge":"0"}`)))
	var got model.NodeClientTraffic
	requireNodeTestSuccess(t, db.First(&got).Error)
	if got.ChartAt != 0 || got.ChartTag != "" || got.ChartUp != 0 || got.ChartDown != 0 || got.Up != cursor.Up || got.Down != cursor.Down {
		t.Fatal("disabling history must clear only pending chart bytes")
	}
}

func TestLocalChartRespectsHistoryToggleWhileCollectorIsRunning(t *testing.T) {
	db := settingTestDB(t)
	s := SettingService{}
	batch := []model.Stats{{Resource: "user", Tag: "sample", Traffic: 15}}
	for _, step := range []struct {
		age  string
		rows int64
	}{{"30", 1}, {"0", 0}, {"30", 1}} {
		payload, err := json.Marshal(map[string]string{"trafficAge": step.age})
		requireNodeTestSuccess(t, err)
		requireNodeTestSuccess(t, s.Save(db, payload))
		requireNodeTestSuccess(t, saveTrafficChart(db, batch, 3600, 60))
		var count int64
		requireNodeTestSuccess(t, db.Model(&model.Stats{}).Count(&count).Error)
		if count != step.rows {
			t.Fatalf("trafficAge=%s: got %d local history rows, want %d", step.age, count, step.rows)
		}
	}
}

func TestNodeChartClientSourcesAndLocalCompatibility(t *testing.T) {
	db := clientTestDB(t)
	s := StatsService{}
	requireNodeTestSuccess(t, db.Create(&[]model.Stats{
		{Resource: "user", Tag: "7", DateTime: 3600, Traffic: 99},
		{Resource: "user", Tag: "7", DateTime: 4200, Direction: true, Traffic: 11},
		{Resource: "node_user", Tag: "7", DateTime: 4200, Direction: true, Traffic: 12},
		{Resource: "node_user", Tag: "7", DateTime: 7200, Traffic: 13},
		{Resource: "node_user", Tag: "7", DateTime: 7800, Traffic: 100},
		{Resource: "node", Tag: "7", DateTime: 4200, Traffic: 98},
		{Resource: "user", Tag: "local", DateTime: 4260, Traffic: 55},
		{Resource: "node_user", Tag: "remote", DateTime: 4200, Traffic: 44},
	}).Error)
	for _, tc := range []struct {
		resource, tag string
		buckets       int
		up, down      int64
	}{
		{"client", "7", 6, 23, 13}, {"user", "7", 60, 11, 0}, {"node", "7", 6, 0, 98},
		{"client", "local", 60, 0, 55}, {"client", "remote", 6, 0, 44},
	} {
		got, err := s.GetStats(tc.resource, tc.tag, 0, 3600, 7200)
		requireNodeTestSuccess(t, err)
		chart := got.(map[string]any)
		var up, down int64
		for _, totals := range chart["stats"].(map[int64][]int64) {
			up += totals[0]
			down += totals[1]
		}
		if chart["numBuckets"] != tc.buckets || up != tc.up || down != tc.down {
			t.Fatalf("want %+v, got %+v", tc, chart)
		}
	}
}
