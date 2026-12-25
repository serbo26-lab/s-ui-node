package service

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestConditionalReadFetchHistoryDoesNotChangeRevision(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	requireNodeTestSuccess(t, saveIPClient(t, db, "new", ipClientPayload()))

	initial, err := s.ReadClientForSave(1)
	requireNodeTestSuccess(t, err)
	if len(initial.Client.SubscriptionFetches) != len(model.SubscriptionFormats()) ||
		initial.Client.SubscriptionFetches[model.SubscriptionClash] != 0 {
		t.Fatal("conditional client view is missing the known empty history")
	}
	requireNodeTestSuccess(t, database.RecordSubscriptionFetch(db, &initial.Client, model.SubscriptionClash, 123))
	requireNodeTestSuccess(t, database.RecordSubscriptionFetch(db, &initial.Client, model.SubscriptionShadowrocket, 456))
	after, err := s.ReadClientForSave(1)
	requireNodeTestSuccess(t, err)
	if after.Revision != initial.Revision {
		t.Fatal("subscription refresh invalidated the protected client revision")
	}
	if after.Client.SubscriptionFetches[model.SubscriptionClash] != 123 ||
		after.Client.SubscriptionFetches[model.SubscriptionShadowrocket] != 456 {
		t.Fatal("conditional client view omitted successful deliveries")
	}
	_, err = s.SaveClientIfCurrent(1, initial.Revision, "links", json.RawMessage("[]"), "fixture", "localhost")
	requireNodeTestSuccess(t, err)
}

func TestConditionalReadSurvivesUnavailableOptionalHistory(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	requireNodeTestSuccess(t, saveIPClient(t, db, "new", ipClientPayload()))
	initial, err := s.ReadClientForSave(1)
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, db.Migrator().DropTable(&model.SubscriptionFetch{}))
	after, err := s.ReadClientForSave(1)
	requireNodeTestSuccess(t, err)
	if after.Revision != initial.Revision || after.Client.SubscriptionFetches != nil {
		t.Fatal("unavailable observation changed the guarded read or was reported as known")
	}
	_, err = s.SaveClientIfCurrent(1, initial.Revision, "links", json.RawMessage("[]"), "fixture", "localhost")
	requireNodeTestSuccess(t, err)
}
