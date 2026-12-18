package api

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
)

func TestLoadChangeStampDoesNotDependOnBrowserClock(t *testing.T) {
	if err := database.InitDB(filepath.Join(t.TempDir(), "test.db")); err != nil {
		t.Fatal(err)
	}
	db, err := database.GetDB().DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := s.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	a := ApiService{}
	load := func(query string) map[string]any {
		t.Helper()
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest("GET", "/load"+query, nil)
		result, err := a.getData(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return result.(map[string]any)
	}
	service.MarkChanged(123)
	first := load("")
	stamp, _ := first["changeStamp"].(string)
	if stamp == "" || first["config"] == nil {
		t.Fatal("no full response with stamp")
	}
	query := "?changeStamp=" + stamp + "&lu=9999999999"
	if load(query)["config"] != nil {
		t.Fatal("unchanged poll returned full config")
	}
	service.MarkChanged(123)
	second := load(query)
	if second["config"] == nil || second["changeStamp"] == stamp {
		t.Fatal("second save in one second was missed")
	}
	if load("?changeStamp=previous-process")["config"] == nil {
		t.Fatal("missed restart")
	}
}
