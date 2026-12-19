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

func TestScheduledResetAfterRestart(t *testing.T) {
	logger.InitLogger(logging.ERROR)
	path := filepath.Join(t.TempDir(), "clients.db")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(database.InitDB(path))
	db := database.GetDB()
	clients := []model.Client{
		{Name: "manual", Volume: 7, Up: 7},
		{Name: "automatic", Volume: 7, Up: 7, Enable: true},
	}
	must(db.Create(&clients).Error)
	job := NewResetTrafficJob()
	_, err := job.DepleteClients()
	must(err)
	must(job.SettingService.Save(db, []byte(`{"globalReset":"@daily"}`)))
	must(job.SetGlobalResetLast(time.Now().Unix() - 10))
	pool, err := db.DB()
	must(err)
	must(pool.Close())
	must(database.InitDB(path))
	db = database.GetDB()
	pool, err = db.DB()
	must(err)
	defer pool.Close()
	job = NewResetTrafficJob()
	job.Run()
	job.Run()
	for _, c := range clients {
		var row model.Client
		must(db.First(&row, c.Id).Error)
		if row.Enable != c.Enable || row.TotalUp != 7 || row.Up != 0 || row.QuotaPaused {
			t.Errorf("%s enabled=%v total=%d up=%d paused=%v", row.Name, row.Enable, row.TotalUp, row.Up, row.QuotaPaused)
		}
	}
}
