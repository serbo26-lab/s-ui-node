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
	users, err := inbound.fetchUsers(db, "vless", "name = ?", []any{"at-limit"}, nil)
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
