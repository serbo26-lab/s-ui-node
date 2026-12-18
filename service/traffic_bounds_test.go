package service

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestLifetimeTrafficSaturatesOnEveryReset(t *testing.T) {
	for _, path := range []string{"edit", "editbulk", "periodic", "global"} {
		t.Run(path, func(t *testing.T) {
			db := clientTestDB(t)
			c := createClient(t, db, &model.Client{Name: "limit", Enable: true, AutoReset: true, ResetDays: 1, NextReset: 1, Up: 7, Down: 4, TotalUp: math.MaxInt64 - 1, TotalDown: 17})
			s := &ClientService{}
			restore := *c
			restore.Up, restore.Down = 0, 0
			switch path {
			case "edit":
				requireNodeTestSuccess(t, saveWholeClient(t, db, path, restore))
			case "editbulk":
				requireNodeTestSuccess(t, saveWholeClient(t, db, path, []model.Client{restore}))
			case "global":
				_, err := s.ResetAllClientsTraffic()
				requireNodeTestSuccess(t, err)
			case "periodic":
				_, err := s.ResetClients(db, 200)
				requireNodeTestSuccess(t, err)
			}
			var typ string
			requireNodeTestSuccess(t, db.Raw("SELECT typeof(total_up) FROM clients WHERE id = ?", c.Id).Scan(&typ).Error)
			got := reload(t, db, c.Id)
			if typ != "integer" || got.TotalUp != math.MaxInt64 || got.TotalDown != 21 || got.Up != 0 || got.Down != 0 {
				t.Fatalf("overflow: %s up=%d down=%d lifetime=%d/%d", typ, got.Up, got.Down, got.TotalUp, got.TotalDown)
			}
		})
	}
}

func TestClientTrafficRejectsInvalidWritesAndKeepsQuota(t *testing.T) {
	db := clientTestDB(t)
	c := createClient(t, db, &model.Client{Name: "checked", Enable: true, Up: 7, Down: 4, Volume: 11, TotalUp: 10, TotalDown: 17})
	for _, field := range []string{"up", "down", "totalUp", "totalDown", "volume"} {
		for _, action := range []string{"new", "addbulk", "edit", "editbulk"} {
			value := negativeUsagePayload(c, field, action)
			if err := saveWholeClient(t, db, action, value); err == nil {
				t.Fatalf("%s allowed negative %s", action, field)
			}
		}
	}
	raw := json.RawMessage(`{"id":1,"name":"checked","volume":9223372036854775808}`)
	if _, err := (&ClientService{}).Save(db, "edit", raw, "example.test"); err == nil {
		t.Fatal("oversize quota accepted")
	}
	got := reload(t, db, c.Id)
	if got.Volume != 11 || !got.QuotaReached() || got.Up != 7 || got.Down != 4 || got.TotalUp != 10 || got.TotalDown != 17 {
		t.Fatal("invalid write altered current or lifetime counters")
	}
}

func TestDatabaseInfoAndChartBounds(t *testing.T) {
	db := clientTestDB(t)
	first := createClient(t, db, &model.Client{Name: "first", TotalUp: math.MaxInt64 - 1, TotalDown: 17, Up: 7, Down: 4})
	next := createClient(t, db, &model.Client{Name: "other", TotalUp: 9, TotalDown: 1, Up: 1, Down: 5})
	requireNodeTestSuccess(t, db.Model(next).Update("down", nil).Error)
	server := &ServerService{}
	if got := server.GetDatabaseInfo(); got["clientUp"] != math.MaxInt64 || got["clientDown"] != 22 {
		t.Fatalf("dashboard totals = %v", got)
	}
	requireNodeTestSuccess(t, db.Model(first).Updates(map[string]any{"up": 0, "total_up": int64(math.MaxInt64 - 1)}).Error)
	if got := server.GetDatabaseInfo(); got["clientUp"] != math.MaxInt64 || got["clientDown"] != 22 {
		t.Fatalf("aggregate overflow = %v", got)
	}
	rows := []model.Stats{{Traffic: math.MaxInt64 - 1, Direction: true}, {Traffic: 8, Direction: true}, {Traffic: -9, Direction: true}, {Traffic: 7}}
	merged := mergeStats(rows)
	if len(merged) != 2 || merged[0].Traffic != math.MaxInt64 || merged[1].Traffic != 7 {
		t.Fatalf("bad merge %+v", merged)
	}
	view := (&StatsService{}).downsampleStats(rows, 0, 100, 1).(map[string]any)
	values := view["stats"].(map[int64][]int64)[0]
	if values[0] != math.MaxInt64 || values[1] != 7 {
		t.Fatalf("chart wrapped or accepted negative value %v", values)
	}
}

func negativeUsagePayload(c *model.Client, field, action string) any {
	row := ipClientPayload()
	row[field] = -1
	if action == "edit" || action == "editbulk" {
		row["id"] = c.Id
		row["name"] = c.Name
	}
	if action == "editbulk" || action == "addbulk" {
		return []any{row}
	}
	return row
}
