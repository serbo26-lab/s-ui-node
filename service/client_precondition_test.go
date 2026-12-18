package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func TestConditionalClientSaveRejectsStaleVersionAndPreservesOrdinaryEdit(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sql.Close()
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	if err := saveIPClient(t, db, "new", ipClientPayload()); err != nil {
		t.Fatal(err)
	}
	initial, err := s.ReadClientForSave(1)
	if err != nil {
		t.Fatal(err)
	}
	client := initial.Client
	client.Remark = "operator edit"
	if err := saveIPClient(t, db, "edit", client); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveClientIfCurrent(1, initial.Revision, "del", nil, "test", "localhost"); !errors.Is(err, ErrClientRevision) {
		t.Fatalf("stale delete error: %v", err)
	}
	current, err := s.ReadClientForSave(1)
	if err != nil || current.Revision == initial.Revision {
		t.Fatalf("current version did not change: %v", err)
	}
	if err := db.Model(&model.Client{}).Where("id = 1").Updates(map[string]any{"up": 0, "total_up": 42}).Error; err != nil {
		t.Fatal(err)
	}
	current, err = s.ReadClientForSave(1)
	if err != nil {
		t.Fatal(err)
	}
	links := json.RawMessage(`[{"type":"external","uri":"http://example.test:8080","remark":"example"}]`)
	if _, err := s.SaveClientIfCurrent(1, current.Revision, "links", links, "test", "localhost"); err != nil {
		t.Fatal(err)
	}
	saved := getIPClient(t)
	if saved.Remark != "operator edit" || saved.Up != 0 || saved.TotalUp != 42 ||
		saved.IPControl == nil || *saved.IPControl.Limit != 5 ||
		!strings.Contains(string(saved.Links), "example.test") {
		t.Fatalf("ordinary edit failed to preserve the original client fields")
	}
	current, err = s.ReadClientForSave(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveClientIfCurrent(1, current.Revision, "del", nil, "test", "localhost"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadClientForSave(1); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("guarded delete did not remove the client: %v", err)
	}
}

func TestConditionalClientSaveTracksWarpAndTraffic(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	requireNodeTestSuccess(t, saveIPClient(t, db, "new", ipClientPayload()))
	read := func() ClientSaveView {
		t.Helper()
		view, err := s.ReadClientForSave(1)
		requireNodeTestSuccess(t, err)
		return view
	}
	rejectDelete := func(revision string) {
		t.Helper()
		if _, err := s.SaveClientIfCurrent(1, revision, "del", nil, "test", "localhost"); !errors.Is(err, ErrClientRevision) {
			t.Fatalf("stale delete error: %v", err)
		}
	}
	start := read()
	requireNodeTestSuccess(t, db.Create(&model.WarpProfile{ID: 1, Tag: "test", Options: json.RawMessage("{}")}).Error)
	client := getIPClient(t)
	client.WarpProfiles = &[]uint{1}
	requireNodeTestSuccess(t, saveIPClient(t, db, "edit", client))
	rejectDelete(start.Revision)
	assigned := read()
	if p := assigned.Client.WarpProfiles; p == nil || len(*p) != 1 || (*p)[0] != 1 {
		t.Fatal("conditional read did not return the assigned WARP profile")
	}

	requireNodeTestSuccess(t, db.Model(&model.Client{}).Where("id = 1").Update("down", 45).Error)
	rejectDelete(assigned.Revision)
	payload, err := json.Marshal([]model.Client{assigned.Client})
	requireNodeTestSuccess(t, err)
	for action, data := range map[string]json.RawMessage{"editbulk": payload, "links": json.RawMessage("[]")} {
		if _, err := s.SaveClientIfCurrent(1, assigned.Revision, action, data, "test", "localhost"); !errors.Is(err, ErrClientRevision) {
			t.Fatalf("stale %s error: %v", action, err)
		}
	}
	current := read()
	if current.Client.Down != 45 || current.Client.TotalDown != 0 {
		t.Fatal("rejected save moved traffic into lifetime")
	}
	_, err = s.SaveClientIfCurrent(1, current.Revision, "links", json.RawMessage("[]"), "test", "localhost")
	requireNodeTestSuccess(t, err)
	saved := getIPClient(t)
	if saved.Down != 45 || saved.WarpProfiles == nil || len(*saved.WarpProfiles) != 1 {
		t.Fatal("link edit lost traffic or WARP assignment")
	}
}
