package sub

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestQuotaBoundaryBeforeDepletionJob(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	engine, prefix := antiProbingSubEngine(t)
	endpoint := prefix + "regression-real"
	for _, fields := range []map[string]any{
		{"expiry": time.Now().Unix() - 1},
		{"volume": 100, "up": 40, "down": 60, "expiry": 0},
	} {
		if err := database.GetDB().Model(&model.Client{}).Where("name = ?", "regression-real").Updates(fields).Error; err != nil {
			t.Fatal(err)
		}
		for _, format := range []string{"", "?format=happ", "?format=json", "?format=clash"} {
			rr := httptest.NewRecorder()
			engine.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, endpoint+format, nil))
			if rr.Code != http.StatusBadRequest || rr.Header().Get("Subscription-Userinfo") != "" {
				t.Errorf("inactive subscription %q served (%d)", format, rr.Code)
			}
		}
	}
}
