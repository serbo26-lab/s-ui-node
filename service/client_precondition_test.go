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
