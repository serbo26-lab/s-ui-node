package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func importedClientFixture(t *testing.T) (*ConfigService, model.Client) {
	t.Helper()
	s := lifecycleService(t)
	db := database.GetDB()
	pool, err := db.DB()
	requireNodeTestSuccess(t, err)
	t.Cleanup(func() { pool.Close() })
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	inbound := &model.Inbound{Id: 7, Type: "http", Tag: "local", Options: json.RawMessage(`{"listen_port":8080}`), Addrs: json.RawMessage("[]")}
	requireNodeTestSuccess(t, db.Create(inbound).Error)
	client := model.Client{
		Id: 1, Name: "customer", Enable: true, Group: "existing", CreatedAt: 100,
		Config:   json.RawMessage(`{"http":{"username":"separate-login","password":"fixture"},"vless":{"name":"customer","uuid":"00000000-0000-4000-8000-000000000022"}}`),
		Inbounds: json.RawMessage("[7]"), NodeGeneration: 8,
		Links:      json.RawMessage(`[{"type":"local","remark":"local","uri":"http://separate-login:fixture@old.example:8080#local"},{"type":"external","remark":"manual","uri":"https://manual.test"}]`),
		DelayStart: true, AutoReset: true, ResetDays: 30, NextReset: 2000000000,
		Up: 12, Down: 34, TotalUp: 56, TotalDown: 78,
	}
	requireNodeTestSuccess(t, db.Create(&client).Error)
	return s, client
}

func TestConditionalLinksKeepImportedIdentityAndAssignments(t *testing.T) {
	s, before := importedClientFixture(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, db.Create(&model.WarpProfile{ID: 1, Tag: "profile", Options: json.RawMessage("{}")}).Error)
	requireNodeTestSuccess(t, db.Create(&model.WarpAssignment{ClientID: 1, ProfileID: 1, Cursor: 0}).Error)
	requireNodeTestSuccess(t, db.Create(&model.ClientNode{ClientId: 1, NodeId: 9, Generation: 4, Active: false}).Error)
	view, err := s.ReadClientForSave(1)
	requireNodeTestSuccess(t, err)
	for _, invalid := range []string{"null", "[null]", "{}"} {
		if _, err := s.SaveClientIfCurrent(1, view.Revision, "links", json.RawMessage(invalid), "test", "current.example"); err == nil {
			t.Fatal("invalid links accepted")
		}
	}
	links := json.RawMessage(`[{"type":"local","uri":"http://stale.test"},{"type":"external","remark":"manual","uri":"https://manual.test"},{"type":"external","remark":"new","uri":"https://manual.test"}]`)
	_, err = s.SaveClientIfCurrent(1, view.Revision, "links", links, "test", "current.example")
	requireNodeTestSuccess(t, err)
	got := getIPClient(t)
	if !bytes.Equal(got.Config, before.Config) || got.Up != 12 || got.Down != 34 || got.TotalUp != 56 || got.TotalDown != 78 || got.NodeGeneration != 8 || !got.AutoReset || !got.DelayStart || got.Group != "existing" {
		t.Fatal("link edit changed imported credentials, rights, schedule or counters")
	}
	if strings.Count(string(got.Links), "manual.test") != 2 || !strings.Contains(string(got.Links), "separate-login:fixture@current.example:8080") || strings.Contains(string(got.Links), "stale.test") {
		t.Fatal("link edit lost a manual row or failed to rebuild local credentials")
	}
	var warp model.WarpAssignment
	requireNodeTestSuccess(t, db.First(&warp).Error)
	var grant model.ClientNode
	requireNodeTestSuccess(t, db.First(&grant).Error)
	if warp.Cursor != 0 || grant.Active || grant.Generation != 4 {
		t.Fatal("link edit changed assignment state")
	}
	if _, err = s.SaveClientIfCurrent(1, view.Revision, "links", json.RawMessage("[]"), "test", "current.example"); !errors.Is(err, ErrClientRevision) {
		t.Fatal("stale link edit was accepted")
	}
}

func TestOrdinaryEditKeepsImportedLoginAndUpdatesDerivedNames(t *testing.T) {
	_, client := importedClientFixture(t)
	db := database.GetDB()
	client.Expiry = 2000000000
	client.Config = json.RawMessage(`{"http":{"username":"customer","password":"changed"},"vless":{"name":"customer","uuid":"00000000-0000-4000-8000-000000000022"}}`)
	requireNodeTestSuccess(t, saveWholeClient(t, db, "edit", client))
	got := getIPClient(t)
	if got.Expiry != client.Expiry || !strings.Contains(string(got.Config), "separate-login") || !strings.Contains(string(got.Links), "separate-login:changed@example.com") {
		t.Fatal("ordinary edit lost the independent imported login or ignored a password change")
	}
	got.Name = "renamed"
	requireNodeTestSuccess(t, saveWholeClient(t, db, "edit", got))
	got = getIPClient(t)
	if !strings.Contains(string(got.Config), `"name":"renamed"`) || !strings.Contains(string(got.Config), `"username":"separate-login"`) {
		t.Fatal("rename failed to distinguish derived names from independent credentials")
	}
	got.Config, got.Links = nil, nil
	requireNodeTestSuccess(t, saveWholeClient(t, db, "edit", got))
	got = getIPClient(t)
	if !strings.Contains(string(got.Config), "separate-login") || !strings.Contains(string(got.Links), "manual.test") {
		t.Fatal("omitted credentials or manual links were cleared")
	}
}

func TestOrdinaryNewAndRenameKeepNativeIdentity(t *testing.T) {
	db := clientTestDB(t)
	seed := ipClientPayload()
	seed["config"] = map[string]any{"http": map[string]string{"username": "old", "password": "fixture"}, "vless": map[string]string{"name": "old"}}
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", seed))
	got := getIPClient(t)
	if strings.Count(string(got.Config), `"client"`) != 2 {
		t.Fatal("new credentials did not follow the client name")
	}
	got.Name = "renamed"
	requireNodeTestSuccess(t, saveWholeClient(t, db, "edit", got))
	if strings.Count(string(getIPClient(t).Config), `"renamed"`) != 2 {
		t.Fatal("rename left derived credentials stale")
	}
}

func TestOrdinaryEditKeepsOmittedLocalSelection(t *testing.T) {
	_, client := importedClientFixture(t)
	db := database.GetDB()
	body, err := json.Marshal(client)
	requireNodeTestSuccess(t, err)
	var edit map[string]any
	requireNodeTestSuccess(t, json.Unmarshal(body, &edit))
	delete(edit, "inbounds")
	delete(edit, "config")
	delete(edit, "links")
	edit["desc"] = "description only"
	requireNodeTestSuccess(t, saveWholeClient(t, db, "edit", edit))
	got := getIPClient(t)
	if got.Desc != edit["desc"] || !bytes.Equal(got.Inbounds, client.Inbounds) || !strings.Contains(string(got.Links), "separate-login:fixture@example.com") || !strings.Contains(string(got.Links), "manual.test") {
		t.Fatal("omitted inbound list must keep local selection and rebuild only local links")
	}

	edit["inbounds"] = []uint{}
	requireNodeTestSuccess(t, saveWholeClient(t, db, "edit", edit))
	got = getIPClient(t)
	if string(got.Inbounds) != "[]" || strings.Contains(string(got.Links), "separate-login") || !strings.Contains(string(got.Links), "manual.test") {
		t.Fatal("explicit empty inbound list must remove only local links")
	}
}
