package sub

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestSuccessfulSubscriptionFetchesAreFormatSpecific(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	handler, prefix := antiProbingSubEngine(t)
	db := database.GetDB()
	var client model.Client
	if err := db.Where("name = ?", "regression-real").First(&client).Error; err != nil {
		t.Fatal(err)
	}
	call := func(method, name, query, agent string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, prefix+name+query, nil)
		req.Header.Set("User-Agent", agent)
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d", method, query, w.Code, want)
		}
	}
	call(http.MethodHead, "regression-real", "?format=clash", "", 200)
	call(http.MethodGet, "regression-real", "?format=invalid", "", 400)
	call(http.MethodGet, "regression-off", "?format=happ", "", 400)
	var rows int64
	if err := db.Model(&model.SubscriptionFetch{}).Count(&rows).Error; err != nil || rows != 0 {
		t.Fatal("unsuccessful fetch or HEAD was recorded")
	}
	call(http.MethodGet, "regression-real", "?format=clash", "", 200)
	call(http.MethodGet, "regression-real", "?format=happ", "", 200)
	call(http.MethodGet, "regression-real", "", "sing-box/fixture", 200)
	call(http.MethodGet, "regression-real", "", "synthetic-agent", 200)
	var fetched []model.SubscriptionFetch
	if err := db.Where("client_id = ?", client.Id).Find(&fetched).Error; err != nil {
		t.Fatal(err)
	}
	if len(fetched) != 4 {
		t.Fatalf("format tracking rows: %d", len(fetched))
	}
	for i := range fetched {
		if fetched[i].LastFetchedAt <= 0 || fetched[i].CreatedAt != client.CreatedAt || fetched[i].Format == model.SubscriptionShadowrocket {
			t.Fatal("missing timestamp or incorrect client identity")
		}
	}
	call(http.MethodGet, "regression-real", "?format=clash", "", 200)
	if err := db.Model(&model.SubscriptionFetch{}).Count(&rows).Error; err != nil || rows != int64(len(fetched)) {
		t.Fatal("repeat fetch created history rows")
	}
}
