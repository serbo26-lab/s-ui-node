package service

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestRemoteUsageResetBoundariesAndStaleCards(t *testing.T) {
	s, card := importedClientFixture(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, db.Model(&card).Updates(map[string]any{"up": 0, "down": 0}).Error)
	var start int64
	for _, action := range []string{"all", "all", "editbulk", "edit", "conditional"} {
		before, err := s.ReadClientForSave(card.Id)
		requireNodeTestSuccess(t, err)
		stampBefore, err := editorRevision(before.Client)
		requireNodeTestSuccess(t, err)
		reset := json.RawMessage(`[{"id":1,"up":0,"down":0}]`)
		switch action {
		case "all":
			_, err = s.ClientService.ResetAllClientsTraffic()
		case "conditional":
			_, err = s.SaveClientIfCurrent(card.Id, before.Revision, "editbulk", reset, "test", "example.test")
		case "edit":
			data, marshalErr := json.Marshal(before.Client)
			requireNodeTestSuccess(t, marshalErr)
			_, err = s.Save("clients", action, data, "", "test", "example.test", "")
		case "editbulk":
			_, err = s.Save("clients", action, reset, "", "test", "example.test", "")
		}
		requireNodeTestSuccess(t, err)
		after := reload(t, db, card.Id)
		if after.UsageStartNS <= start || after.UsageStartNS > time.Now().UnixNano() {
			t.Fatalf("%s did not advance an apparently empty account", action)
		}
		start = after.UsageStartNS
		stampAfter, err := editorRevision(after)
		requireNodeTestSuccess(t, err)
		if stampBefore == stampAfter {
			t.Fatal("editor revision missed reset")
		}
		_, err = s.SaveClientIfCurrent(card.Id, before.Revision, "editbulk", reset, "test", "example.test")
		if !errors.Is(err, ErrClientRevision) {
			t.Fatal("stale zero-counter reset was accepted")
		}
	}
	for _, patch := range []string{`[{"id":1,"remark":"after"}]`, `[{"id":1,"up":0,"down":0,"preserveTraffic":true}]`} {
		_, err := s.Save("clients", "editbulk", []byte(patch), "", "test", "example.test", "")
		requireNodeTestSuccess(t, err)
	}
	stored := reload(t, db, card.Id)
	stored.PreserveTraffic = true
	stored.Expiry = time.Now().Unix() + 86400
	body, err := json.Marshal(stored)
	requireNodeTestSuccess(t, err)
	_, err = s.Save("clients", "edit", body, "", "test", "example.test", "")
	requireNodeTestSuccess(t, err)
	if got := reload(t, db, card.Id); got.UsageStartNS != start || got.TotalUp != card.TotalUp || got.TotalDown != card.TotalDown {
		t.Fatal("ordinary renewal or partial edit moved the quota boundary")
	}
}

func TestRemoteUsageScheduledResetUsesDueTime(t *testing.T) {
	db := clientTestDB(t)
	const now int64 = 2_000_000_000
	for _, delay := range []int64{0, 15, 3*86400 + 15} {
		c := createClient(t, db, &model.Client{Name: "monthly", AutoReset: true, ResetDays: 1, NextReset: now - delay, Up: 20})
		_, err := (&ClientService{}).ResetClients(db, now+1)
		requireNodeTestSuccess(t, err)
		stored := reload(t, db, c.Id)
		if stored.UsageStartNS != time.Unix(now-delay%86400, 0).UnixNano() || stored.TotalUp != 20 || stored.Up != 0 {
			t.Fatalf("incorrect period after %d s delay: %d", delay, stored.UsageStartNS)
		}
	}
}
