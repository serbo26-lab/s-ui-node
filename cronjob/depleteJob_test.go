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
	clients := []model.Client{
		{Name: "ended", Enable: true, Expiry: now - 1},
		{Name: "quota", Enable: true, Volume: 10, Up: 4, Down: 6},
		{Name: "current", Enable: true, Volume: 10, Up: 4, Down: 5, Expiry: now + 3600},
		{Name: "reset", Enable: true, Up: 20, AutoReset: true, ResetDays: 1, NextReset: now - 1},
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
	// A normal poll with no due limits must not trigger the maintenance cycle.
	if err := db.Model(&clients[3]).Updates(map[string]any{"up": 21, "next_reset": now - 1}).Error; err != nil {
		t.Fatal(err)
	}
	job.Run()
	checkResetUsage(t, 21)
	job.nextMaintenance = time.Time{}
	job.Run()
	checkResetUsage(t, 0)
}

func checkResetUsage(t *testing.T, want int64) {
	t.Helper()
	var client model.Client
	if err := database.GetDB().First(&client, "name = ?", "reset").Error; err != nil || client.Up != want {
		t.Fatalf("periodic usage %d, want %d: %v", client.Up, want, err)
	}
}
