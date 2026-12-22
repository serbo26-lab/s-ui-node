package service

import (
	"github.com/alireza0/s-ui/database/model"
	"testing"
)

func TestQuotaBoundaryStopsLocalAccessAndPersistsRevocation(t *testing.T) {
	db := wholeNodeDB(t)
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", map[string]any{
		"name": "at-limit", "enable": true, "config": map[string]any{}, "inbounds": []uint{21}, "nodes": []uint{1}, "links": []any{},
	}))
	requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("name = ?", "at-limit").Updates(map[string]any{"volume": 100, "up": 40, "down": 60}).Error)
	inbound := InboundService{}
	names, err := inbound.enabledClientNames(db, 21)
	requireNodeTestSuccess(t, err)
	users, err := inbound.fetchUsers(db, "vless", "name = ?", []any{"at-limit"}, nil, 0)
	requireNodeTestSuccess(t, err)
	if _, found := names["at-limit"]; found || len(users) != 0 {
		t.Error("exhausted user still in local inbound")
	}
	_, err = (&ClientService{}).DepleteClients()
	requireNodeTestSuccess(t, err)
	var c model.Client
	requireNodeTestSuccess(t, db.First(&c, "name = ?", "at-limit").Error)
	if c.Enable || c.NodeGeneration == 0 || c.Up != 40 || c.Down != 60 {
		t.Error("quota boundary did not revoke without erasing counters")
	}
}

func TestQuotaBoundaryReopensBeforeDepletionJob(t *testing.T) {
	for _, action := range []string{"edit", "editbulk", "counter", "global", "periodic"} {
		t.Run(action, func(t *testing.T) {
			db := wholeNodeDB(t)
			seed := map[string]any{"name": "on-limit", "enable": true, "config": map[string]any{}, "inbounds": []uint{21}, "nodes": []uint{1}, "links": []any{}}
			requireNodeTestSuccess(t, saveWholeClient(t, db, "new", seed))
			requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("id = ?", 1).Updates(map[string]any{"volume": 100, "up": 40, "down": 60, "auto_reset": true, "reset_days": 1, "next_reset": 10}).Error)
			var before, after model.Client
			requireNodeTestSuccess(t, db.First(&before, 1).Error)
			api := ClientService{}
			var changed []uint
			var err error
			switch action {
			case "global":
				changed, err = api.ResetAllClientsTraffic()
			case "periodic":
				changed, err = api.ResetClients(db, 100)
			case "edit":
				changed, err = api.Save(db, "edit", []byte(`{"id":1,"name":"on-limit","enable":true,"volume":101,"preserveTraffic":true}`), "example.com")
			case "editbulk":
				changed, err = api.Save(db, "editbulk", []byte(`[{"id":1,"volume":101}]`), "example.com")
			case "counter":
				changed, err = api.Save(db, "editbulk", []byte(`[{"id":1,"up":0,"down":0}]`), "example.com")
			}
			requireNodeTestSuccess(t, err)
			requireNodeTestSuccess(t, db.First(&after, 1).Error)
			if len(changed) != 1 || changed[0] != 21 || after.NodeGeneration <= before.NodeGeneration || !after.HasAccessAt(100) {
				t.Errorf("missing refresh: local=%v generation=%d->%d", changed, before.NodeGeneration, after.NodeGeneration)
			}
			if after.TotalUp+after.Up != 40 || after.TotalDown+after.Down != 60 {
				t.Error("quota change lost usage")
			}
		})
	}
}
