package api

import (
	"encoding/json"
	"maps"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
)

func panelLoader(t *testing.T, a *ApiService) func(string) map[string]any {
	t.Helper()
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
	return func(query string) map[string]any {
		t.Helper()
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest("GET", "/load"+query, nil)
		result, err := a.getData(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return result.(map[string]any)
	}
}

func TestLoadChangeStampDoesNotDependOnBrowserClock(t *testing.T) {
	load := panelLoader(t, &ApiService{})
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

func TestClientUsagePoll(t *testing.T) {
	a := &ApiService{browserClients: true}
	load := panelLoader(t, a)
	client := model.Client{Name: "sample", CreatedAt: 123, Config: json.RawMessage(`{}`)}
	db := database.GetDB()
	if err := db.Create(&client).Error; err != nil {
		t.Fatal(err)
	}
	full := load("?clientUsage=1")
	if full["clientUsage"] != nil || full["clients"] == nil {
		t.Fatal("expected a single client list on initial load")
	}
	query := "?changeStamp=" + full["changeStamp"].(string)
	if load(query)["clientUsage"] != nil {
		t.Fatal("ordinary polls must stay small")
	}
	for _, bytes := range []int64{4096, 0} {
		if err := db.Model(&client).Updates(map[string]any{"up": bytes, "down": bytes * 2, "online_at": 456}).Error; err != nil {
			t.Fatal(err)
		}
		status := load(query + "&clientUsage=1")
		if status["config"] != nil || status["clients"] != nil {
			t.Fatal("traffic forced a full refresh")
		}
		assertCounterFields(t, status["clientUsage"], client.Id, bytes)
	}
	a.browserClients = false
	if load(query + "&clientUsage=1")["clientUsage"] != nil {
		t.Fatal("token API exposed browser-only data")
	}
}

func assertCounterFields(t *testing.T, usage any, id uint, up int64) {
	t.Helper()
	got, err := json.Marshal(usage)
	var rows []map[string]int64
	if err != nil || json.Unmarshal(got, &rows) != nil {
		t.Fatal("invalid usage response")
	}
	want := map[string]int64{"id": int64(id), "createdAt": 123, "up": up, "down": up * 2, "onlineAt": 456}
	if len(rows) != 1 || !maps.Equal(rows[0], want) {
		t.Fatalf("unexpected usage response %s", got)
	}
}
