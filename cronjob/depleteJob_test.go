package cronjob

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/op/go-logging"
)

func TestDepletePollBetweenMinuteRuns(t *testing.T) {
	logger.InitLogger(logging.ERROR)
	if err := database.InitDB(filepath.Join(t.TempDir(), "clients.db")); err != nil {
		t.Fatal(err)
	}
	db := database.GetDB()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	now := time.Now().Unix()
	first, second := now-60, now-1
	clients := []model.Client{
		{Name: "ended", Enable: true, Expiry: now - 1},
		{Name: "quota", Enable: true, Volume: 10, Up: 4, Down: 6},
		{Name: "current", Enable: true, Volume: 10, Up: 4, Down: 5, Expiry: now + 3600},
		{Name: "reset", Enable: true, Up: 20, AutoReset: true, ResetDays: 1, NextReset: first},
	}
	if err := db.Create(&clients).Error; err != nil {
		t.Fatal(err)
	}
	job := NewDepleteJob()
	job.Run()
	var active int64
	if err := db.Model(&model.Client{}).Where("enable = ?", true).Count(&active).Error; err != nil || active != 2 {
		t.Fatalf("active count %d: %v", active, err)
	}
	checkResetUsage(t, 0, 20, first)
	// Advance the scheduled boundary. A normal poll with no due limits
	// must leave this second period for the maintenance cycle.
	if err := db.Model(&clients[3]).Updates(map[string]any{"up": 21, "next_reset": second}).Error; err != nil {
		t.Fatal(err)
	}
	job.Run()
	checkResetUsage(t, 21, 20, first)
	job.nextMaintenance = time.Time{}
	job.Run()
	checkResetUsage(t, 0, 41, second)

	// A late maintenance scan of that same boundary must not roll
	// freshly accounted usage into past totals again.
	if err := db.Model(&clients[3]).Updates(map[string]any{"up": 7, "next_reset": second}).Error; err != nil {
		t.Fatal(err)
	}
	job.nextMaintenance = time.Time{}
	job.Run()
	checkResetUsage(t, 7, 41, second)
}

func checkResetUsage(t *testing.T, current, past, start int64) {
	t.Helper()
	var client model.Client
	if err := database.GetDB().First(&client, "name = ?", "reset").Error; err != nil {
		t.Fatal(err)
	}
	if client.Up != current || client.TotalUp != past || client.UsageStartNS != time.Unix(start, 0).UnixNano() {
		t.Fatalf("usage current=%d past=%d start=%d, want %d/%d at %d", client.Up, client.TotalUp, client.UsageStartNS, current, past, time.Unix(start, 0).UnixNano())
	}
}
