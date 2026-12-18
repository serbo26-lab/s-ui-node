package service

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
)

func TestConditionalBulkImportKeepsUnchangedValues(t *testing.T) {
	s, before := importedClientFixture(t)
	apply := func(raw string) model.Client {
		t.Helper()
		view, err := s.ReadClientForSave(1)
		requireNodeTestSuccess(t, err)
		_, err = s.SaveClientIfCurrent(1, view.Revision, "editbulk", json.RawMessage(raw), "test", "current.example")
		requireNodeTestSuccess(t, err)
		return getIPClient(t)
	}
	for _, row := range []string{`[{"id":1,"enable":false}]`, `[{"id":1,"expiry":2000000000,"config":{},"links":[]}]`} {
		got := apply(row)
		if got.Enable || !bytes.Equal(got.Config, before.Config) || !bytes.Equal(got.Links, before.Links) || !got.DelayStart || !got.AutoReset || got.NextReset != 2000000000 || got.ResetDays != 30 || got.Up != 12 || got.Down != 34 || got.TotalUp != 56 || got.TotalDown != 78 || got.Group != "existing" {
			t.Fatal("metadata edit changed unrelated imported data")
		}
	}
	got := apply(`[{"id":1,"name":"renamed","remark":"new-remark"}]`)
	if got.Expiry != 2000000000 || !strings.Contains(string(got.Config), "separate-login") || !strings.Contains(string(got.Config), "renamed") || !strings.Contains(string(got.Links), "new-remark-local") || !strings.Contains(string(got.Links), "manual.test") {
		t.Fatal("rename lost an independent login or left derived information stale")
	}
	got = apply(`[{"id":1,"remark":"updated"}]`)
	if !strings.Contains(string(got.Links), "updated-local") {
		t.Fatal("remark did not refresh the local link")
	}
	got = apply(`[{"id":1,"inbounds":[]}]`)
	if strings.Contains(string(got.Links), "current.example") || !strings.Contains(string(got.Links), "manual.test") {
		t.Fatal("removing inbounds did not remove only local links")
	}
}

func TestBulkEditOnlyRegeneratesAffectedLinks(t *testing.T) {
	_, before := importedClientFixture(t)
	db := database.GetDB()
	second := before
	second.Id, second.Name = 2, "other"
	requireNodeTestSuccess(t, db.Create(&second).Error)
	requireNodeTestSuccess(t, saveWholeClient(t, db, "editbulk", []map[string]any{{"id": 1, "inbounds": []uint{}}, {"id": 2, "expiry": 2000000000}}))
	if !bytes.Equal(reload(t, db, 2).Links, before.Links) {
		t.Fatal("another client's inbound edit rewrote the imported links")
	}
	if err := saveWholeClient(t, db, "editbulk", []map[string]any{{"id": 1, "name": "one"}, {"id": 1, "name": "two"}}); err == nil {
		t.Fatal("duplicate ID accepted")
	}
}

func TestBulkGroupChangePreservesDirectAndDisabledAssignments(t *testing.T) {
	db := groupAssignmentDB(t)
	requireNodeTestSuccess(t, nodes.SaveNodeGroups(nodes.NodeGroupsRequest{NodeID: 1, Groups: []string{"alpha"}}, "fixture"))
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", groupClient("member", "alpha", []uint{2})))
	requireNodeTestSuccess(t, db.Model(&model.Node{}).Where("id = ?", 2).Update("enable", false).Error)
	before := requireClientNodeSources(t, "1", "[1,2]", "[2]", "[1]")
	save := func(row map[string]any) {
		t.Helper()
		row["id"] = 1
		requireNodeTestSuccess(t, saveWholeClient(t, db, "editbulk", []map[string]any{row}))
	}
	save(map[string]any{"group": "beta", "enable": false})
	after := requireClientNodeSources(t, "1", "[2]", "[2]", "[]")
	if after.Enable || after.NodeGeneration <= before.NodeGeneration || !bytes.Equal(after.Config, before.Config) {
		t.Fatal("group move lost credentials or failed to advance access")
	}
	var inactive model.ClientNode
	requireNodeTestSuccess(t, db.First(&inactive, "client_id = ? AND node_id = ?", 1, 1).Error)
	if inactive.Active || inactive.Generation < 2 {
		t.Fatal("missing revocation fence")
	}
	save(map[string]any{"remark": "only metadata"})
	if got := requireClientNodeSources(t, "1", "[2]", "[2]", "[]"); got.NodeGeneration != after.NodeGeneration || got.Enable {
		t.Fatal("metadata change reactivated access")
	}
	save(map[string]any{"group": "alpha", "direct_nodes": []uint{}, "enable": true})
	restored := requireClientNodeSources(t, "1", "[1]", "[]", "[1]")
	if !restored.Enable || restored.NodeGeneration <= after.NodeGeneration {
		t.Fatal("access did not follow group change")
	}
}
