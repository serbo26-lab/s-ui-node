package sub

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/gin-gonic/gin"
)

func TestSubscriptionRefusalsAndDatabaseFailure(t *testing.T) {
	if err := database.InitDB(filepath.Join(t.TempDir(), "access.db")); err != nil {
		t.Fatal(err)
	}
	db := database.GetDB()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	clients := []model.Client{
		{Name: "disabled"},
		{Name: "expired", Enable: true, Expiry: 1},
		{Name: "exhausted", Enable: true, Volume: 10, Up: 4, Down: 6},
	}
	if err := db.Create(&clients).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	NewSubHandler(router.Group("/sub"))
	denied := func(method, path string) {
		t.Helper()
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(method, "/sub/"+path, nil))
		if res.Code != http.StatusBadRequest || res.Header().Get("Subscription-Userinfo") != "" || res.Header().Get("Profile-Title") != "" {
			t.Fatalf("%s %s: expected a refusal without subscription headers", method, path)
		}
	}
	errorsBefore := len(logger.GetLogs(10240, "error"))
	for _, name := range []string{"unknown", "disabled", "expired", "exhausted"} {
		denied(http.MethodHead, name)
		for _, query := range []string{"", "?format=clash", "?format=happ", "?format=json"} {
			denied(http.MethodGet, name+query)
		}
	}
	if len(logger.GetLogs(10240, "error")) != errorsBefore {
		t.Fatal("ordinary access refusals logged as service errors")
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	denied(http.MethodGet, "unavailable")
	denied(http.MethodHead, "unavailable")
	if len(logger.GetLogs(10240, "error")) != errorsBefore+2 {
		t.Fatal("missing database errors")
	}
}
