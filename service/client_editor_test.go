package service

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func editorFixture(t *testing.T) *ConfigService {
	t.Helper()
	s := lifecycleService(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	for _, name := range []string{"first", "second"} {
		row := ipClientPayload()
		row["name"] = name
		requireNodeTestSuccess(t, saveIPClient(t, db, "new", row))
	}
	return s
}

func editorBase(t *testing.T, s *ConfigService) string {
	t.Helper()
	rows, err := s.EditorClients("")
	requireNodeTestSuccess(t, err)
	m := map[uint]string{}
	for _, c := range rows {
		if c.EditRevision == "" || c.Config != nil || c.Links != nil {
			t.Fatal("invalid compact editor projection")
		}
		m[c.Id] = c.EditRevision
	}
	raw, err := json.Marshal(m)
	requireNodeTestSuccess(t, err)
	return string(raw)
}

func TestEditorClientConflictAcrossInterfaces(t *testing.T) {
	s := editorFixture(t)
	rows, err := s.EditorClients("1")
	requireNodeTestSuccess(t, err)
	original := rows[0]
	base := `{"1":"` + original.EditRevision + `"}`
	view, err := s.ReadClientForSave(1)
	requireNodeTestSuccess(t, err)
	data := json.RawMessage(`[{"id":1,"enable":false,"group":"other","volume":5242880,"preserveTraffic":true}]`)
	_, err = s.SaveClientIfCurrent(1, view.Revision, "editbulk", data, "operator", "localhost")
	requireNodeTestSuccess(t, err)
	original.Desc = "new description"
	payload, err := json.Marshal(original.Client)
	requireNodeTestSuccess(t, err)
	_, err = s.SaveEditorClients("edit", payload, base, "browser", "localhost")
	if !errors.Is(err, ErrClientRevision) {
		t.Fatalf("stale edit: %v", err)
	}
	c := getIPClient(t)
	if c.Enable || c.Group != "other" || c.Volume != 5242880 || c.Desc != "" {
		t.Fatal("stale client was written")
	}
}

func TestEditorClientUsageAndGeneration(t *testing.T) {
	s := editorFixture(t)
	db := database.GetDB()
	rows, err := s.EditorClients("1")
	requireNodeTestSuccess(t, err)
	row := rows[0]
	base := `{"1":"` + row.EditRevision + `"}`
	requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("id=1").Updates(map[string]any{"down": 100, "online_at": 300, "total_down": 42}).Error)
	row.PreserveTraffic = true
	row.Desc = "after usage"
	payload, err := json.Marshal(row.Client)
	requireNodeTestSuccess(t, err)
	_, err = s.SaveEditorClients("edit", payload, base, "browser", "localhost")
	requireNodeTestSuccess(t, err)
	c := getIPClient(t)
	if c.Down != 100 || c.OnlineAt != 300 || c.TotalDown != 42 || c.Desc != row.Desc {
		t.Fatal("traffic moved during editor save")
	}
	latest, err := s.EditorClients("1")
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("id=1").Update("node_generation", c.NodeGeneration+1).Error)
	_, err = s.SaveEditorClients("del", json.RawMessage("1"), `{"1":"`+latest[0].EditRevision+`"}`, "browser", "localhost")
	if !errors.Is(err, ErrClientRevision) {
		t.Fatalf("stale generation: %v", err)
	}
}

func TestEditorClientBulkConflictRollsBackAllRows(t *testing.T) {
	s := editorFixture(t)
	base := editorBase(t, s)
	update := json.RawMessage(`[{"id":1,"remark":"one"},{"id":2,"remark":"two"}]`)
	_, err := s.SaveEditorClients("editbulk", update, base, "browser", "localhost")
	requireNodeTestSuccess(t, err)
	base = editorBase(t, s)
	view, err := s.ReadClientForSave(2)
	requireNodeTestSuccess(t, err)
	_, err = s.SaveClientIfCurrent(2, view.Revision, "links", json.RawMessage(`[{"type":"external","uri":"https://example.test/other"}]`), "operator", "localhost")
	requireNodeTestSuccess(t, err)
	for _, test := range []struct{ action, data, base string }{
		{"delbulk", "[1,2]", base},
		{"editbulk", `[{"id":1,"remark":"lost"},{"id":2,"remark":"lost"}]`, base},
		{"del", "1", ""},
		{"del", "1", "null"},
		{"del", "1", editorBase(t, s)},
		{"delbulk", "[1,1]", editorBase(t, s)},
		{"delbulk", "[1,2]", "{}"},
	} {
		_, err = s.SaveEditorClients(test.action, json.RawMessage(test.data), test.base, "browser", "localhost")
		if !errors.Is(err, ErrClientRevision) {
			t.Fatalf("%s stale/invalid base: %v", test.action, err)
		}
	}
	if getIPClient(t).Remark != "one" {
		t.Fatal("changed unaffected row")
	}
	_, err = s.SaveEditorClients("delbulk", json.RawMessage("[1,2]"), editorBase(t, s), "browser", "localhost")
	requireNodeTestSuccess(t, err)
	rows, err := s.EditorClients("")
	requireNodeTestSuccess(t, err)
	if len(rows) != 0 {
		t.Fatal("fresh bulk delete failed")
	}
}
