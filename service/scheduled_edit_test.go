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

func TestRenewalRefreshesLocalAccessAfterDepletion(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		open, enabled, advance, refresh bool
	}{
		{"scheduled", false, true, true, true},
		{"drained before renewal", true, true, true, true},
		{"manual pause", true, false, true, false},
		{"unchanged deadline", true, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c := importedClientFixture(t)
			db := database.GetDB()
			due := time.Now().Unix() - 12
			values := map[string]any{"delay_start": false, "next_reset": due, "volume": 1000, "up": 981, "down": 19, "enable": tc.enabled}
			edit := map[string]any{"id": c.Id, "expiry": due + 60*86400, "preserveTraffic": true}
			if tc.advance {
				edit["nextReset"] = due + 30*86400
			}
			if tc.open {
				values["up"], values["usage_start_ns"] = 17, time.Unix(due, 0).UnixNano()
			} else {
				edit["scheduledReset"], edit["preserveTraffic"], edit["up"], edit["down"] = due, false, 0, 0
			}
			requireNodeTestSuccess(t, db.Model(&c).Updates(values).Error)
			data, err := json.Marshal([]map[string]any{edit})
			requireNodeTestSuccess(t, err)
			ids, err := s.ClientService.editBulk(db, data, "example.test")
			requireNodeTestSuccess(t, err)
			if tc.refresh && (len(ids) != 1 || ids[0] != 7) || !tc.refresh && len(ids) != 0 {
				t.Errorf("refresh=%t, got inbounds %v", tc.refresh, ids)
			}
		})
	}
}
