package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestRenewalRollsOnlyUnprocessedCycles(t *testing.T) {
	type scenario struct {
		name   string
		offset int64
		open   bool
	}
	run := func(t *testing.T, tc scenario) {
		t.Helper()
		s, c := importedClientFixture(t)
		db := database.GetDB()
		due := time.Now().Unix() - 12
		start := time.Unix(due, 0).UnixNano()
		if tc.offset != 0 {
			start += tc.offset - 1
		} else {
			start = 0
		}
		requireNodeTestSuccess(t, db.Model(&c).Updates(map[string]any{"delay_start": false, "next_reset": due, "usage_start_ns": start, "up": 17, "down": 19, "total_up": 55, "total_down": 77, "enable": false}).Error)
		view, err := s.ReadClientForSave(c.Id)
		requireNodeTestSuccess(t, err)
		ordinary, err := s.ClientService.Get("1")
		requireNodeTestSuccess(t, err)
		checkCycleViews(t, tc.open, view.Client, (*ordinary)[0])
		next := due + 86400
		data := json.RawMessage(fmt.Sprintf(`[{"id":1,"nextReset":%d,"scheduledReset":%d,"preserveTraffic":false,"up":0,"down":0}]`, next, due))
		_, err = s.SaveClientIfCurrent(c.Id, view.Revision, "editbulk", data, "test", "example.test")
		requireNodeTestSuccess(t, err)
		_, err = s.SaveClientIfCurrent(c.Id, view.Revision, "editbulk", data, "test", "example.test")
		if !errors.Is(err, ErrClientRevision) {
			t.Error("accepted a stale revision")
		}
		_, err = s.Save("clients", "editbulk", data, "", "test", "example.test", "")
		if err == nil {
			t.Error("accepted a repeated deadline")
		}
		stored := reload(t, db, c.Id)
		if stored.Enable || stored.NextReset != next || stored.UsageStartNS != max(start, time.Unix(due, 0).UnixNano()) {
			t.Error("lost the boundary or manual pause")
		}
		got := [4]int64{stored.Up, stored.Down, stored.TotalUp, stored.TotalDown}
		want := [4]int64{0, 0, 72, 96}
		if tc.open {
			want = [4]int64{17, 19, 55, 77}
		}
		if got != want {
			t.Errorf("counters %v, want %v", got, want)
		}
	}
	for _, tc := range []scenario{
		{"due", 0, false}, {"already open", 1, true}, {"later manual", 2, true}, {"older manual", -2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run(t, tc)
		})
	}
}

func checkCycleViews(t *testing.T, expected bool, cards ...model.Client) {
	t.Helper()
	for _, card := range cards {
		raw, err := json.Marshal(card)
		requireNodeTestSuccess(t, err)
		var state struct {
			Open bool `json:"usageCycleOpen"`
		}
		requireNodeTestSuccess(t, json.Unmarshal(raw, &state))
		if state.Open != expected {
			t.Error("wrong quota period projection")
		}
	}
}
