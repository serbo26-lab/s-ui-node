package database

import (
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestSubscriptionFetchKeepsLatestPerIdentityAndFormat(t *testing.T) {
	requireNodeTestSuccess(t, InitDB(filepath.Join(t.TempDir(), "panel.db")))
	client := model.Client{Id: 1, Name: "synthetic", CreatedAt: 100}
	requireNodeTestSuccess(t, db.Create(&client).Error)
	for _, at := range []int64{200, 300, 250, 300} {
		requireNodeTestSuccess(t, RecordSubscriptionFetch(db, &client, model.SubscriptionClash, at))
	}
	clients := []model.Client{client}
	requireNodeTestSuccess(t, HydrateSubscriptionFetches(db, clients))
	history := clients[0].SubscriptionFetches
	if history[model.SubscriptionClash] != 300 || history[model.SubscriptionHapp] != 0 || history[model.SubscriptionJSON] != 0 {
		t.Fatalf("unexpected fetch history: %v", history)
	}
	var count int64
	requireNodeTestSuccess(t, db.Model(&model.SubscriptionFetch{}).Count(&count).Error)
	if count != 1 {
		t.Fatal("stored request history instead of latest timestamp")
	}
	stale := client
	requireNodeTestSuccess(t, db.Model(&client).Update("created_at", 400).Error)
	requireNodeTestSuccess(t, RecordSubscriptionFetch(db, &stale, model.SubscriptionClash, 500))
	client.CreatedAt = 400
	clients = []model.Client{client}
	requireNodeTestSuccess(t, HydrateSubscriptionFetches(db, clients))
	if clients[0].SubscriptionFetches[model.SubscriptionClash] != 0 {
		t.Fatal("previous client identity was exposed")
	}
	requireNodeTestSuccess(t, RecordSubscriptionFetch(db, &client, model.SubscriptionClash, 600))
	contents, err := GetDb("")
	requireNodeTestSuccess(t, err)
	backup := openBackup(t, contents)
	var row model.SubscriptionFetch
	requireNodeTestSuccess(t, backup.First(&row).Error)
	if row.LastFetchedAt != 600 || row.CreatedAt != 400 {
		t.Fatal("last delivery was missing from native backup")
	}
	requireNodeTestSuccess(t, DeleteSubscriptionFetches(db, []uint{1}))
	requireNodeTestSuccess(t, db.Model(&model.SubscriptionFetch{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("deleted client retained telemetry")
	}
}
