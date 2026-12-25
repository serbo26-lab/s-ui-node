package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/antiabuse/engine"
	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	ipcontrol "github.com/alireza0/s-ui/antiabuse/panel"
	ipruntime "github.com/alireza0/s-ui/antiabuse/runtime"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func registerTestIPControl(t *testing.T) *ipcontrol.Controller {
	t.Helper()
	runtime, err := ipruntime.New(engine.DefaultProfile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ipcontrol.NewController(ipcontrol.NewStore(database.GetDB()), runtime, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ipcontrol.Register(c)
	t.Cleanup(func() { ipcontrol.Unregister(c) })
	return c
}

func TestIPControlRoutesRequireExistingAuthentication(t *testing.T) {
	server := loginEngine(t)
	registerTestIPControl(t)
	for _, path := range []string{"settings", "groups", "clients?ids=1", "events"} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/api/antiabuse/"+path, nil)
		request.Header.Set("X-Requested-With", "XMLHttpRequest")
		server.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatal("IP control bypassed session authentication")
		}
		response = httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/apiv2/antiabuse/"+path, nil))
		if !strings.Contains(response.Body.String(), "invalid token") {
			t.Fatal("IP control bypassed token authentication")
		}
	}
}

func TestIPControlTokenAPIValidatesAndSavesConfiguration(t *testing.T) {
	srv, token := apiv2TestServer(t)
	c := registerTestIPControl(t)
	call := func(method, path, body string) Msg {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+"/apiv2/antiabuse/"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Token", token)
		response, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var result Msg
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if !call("GET", "settings", "").Success {
		t.Fatal("configuration unavailable through authenticated API")
	}
	for _, path := range []string{"clients?ids=0", "clients?ids=1,bad", "events?limit=0", "events?before=bad", "events?client_id=0", "events?client_id=bad", "events?client_created_at=1", "events?client_id=1&client_created_at=-1", "events?confirmed_only=bad"} {
		if call("GET", path, "").Success {
			t.Fatal("invalid query accepted")
		}
	}
	value, err := c.Configuration()
	if err != nil {
		t.Fatal(err)
	}
	value.Enabled = true
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if !call("POST", "settings", string(body)).Success {
		t.Fatal("valid settings rejected")
	}
	if call("POST", "settings", string(body)).Success {
		t.Fatal("stale form overwrote current settings")
	}
	if call("POST", "settings", `{"unknown":true}`).Success {
		t.Fatal("unknown setting accepted")
	}
	if !call("GET", "clients?ids=1,2", "").Success {
		t.Fatal("readonly client status unavailable")
	}
}

func TestIPControlConfirmedHistoryAndCursorThroughTokenAPI(t *testing.T) {
	srv, token := apiv2TestServer(t)
	registerTestIPControl(t)
	db := database.GetDB()
	for _, value := range []any{
		&model.Client{Id: 1, Name: "synthetic", CreatedAt: 100},
		&model.Client{Id: 2, Name: "other", CreatedAt: 200},
		&ipmodel.Excess{ClientID: 1, CreatedAt: 100, LastExceededAt: 500},
		&ipmodel.Event{ClientID: 1, CreatedAt: 100, At: 450, Code: "admission_changed", Denied: 1},
		&ipmodel.Event{ClientID: 1, CreatedAt: 100, At: 500, Code: ipmodel.ExcessEvent, Denied: 1},
		&ipmodel.Event{ClientID: 1, CreatedAt: 100, At: 600, Code: "admission_changed"},
		&ipmodel.Event{ClientID: 1, CreatedAt: 50, At: 700, Code: ipmodel.ExcessEvent},
		&ipmodel.Event{ClientID: 2, CreatedAt: 200, At: 800, Code: ipmodel.ExcessEvent},
	} {
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	var status ipcontrol.ClientStatuses
	readIPControlAPI(t, srv, token, "clients?ids=1,2", &status)
	if len(status.Clients) != 2 || status.Clients[0].LastExceededAt == nil || *status.Clients[0].LastExceededAt != 500 || status.Clients[1].LastExceededAt == nil || *status.Clients[1].LastExceededAt != 0 {
		t.Fatal("durable last excess was not returned for exact clients")
	}
	var rows []ipmodel.Event
	readIPControlAPI(t, srv, token, "events?client_id=1&client_created_at=100&confirmed_only=true", &rows)
	if len(rows) != 2 || rows[0].At != 500 || rows[0].Denied != 1 || rows[1].At != 450 {
		t.Fatal("confirmed filter included another identity or unconfirmed event")
	}
	readIPControlAPI(t, srv, token, "events?client_id=1&client_created_at=100&limit=1", &rows)
	if len(rows) != 1 || rows[0].At != 600 {
		t.Fatal("wrong filtered page")
	}
	readIPControlAPI(t, srv, token, fmt.Sprintf("events?client_id=1&client_created_at=100&before=%d", rows[0].ID), &rows)
	if len(rows) != 2 || rows[0].At != 500 || rows[1].At != 450 {
		t.Fatal("cursor dropped filtered history")
	}
}

func readIPControlAPI(t *testing.T, srv *httptest.Server, token, path string, target any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/apiv2/antiabuse/"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Token", token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var result struct {
		Success bool            `json:"success"`
		Obj     json.RawMessage `json:"obj"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || !result.Success {
		t.Fatalf("IP read failed: %v", err)
	}
	if err := json.Unmarshal(result.Obj, target); err != nil {
		t.Fatal(err)
	}
}
