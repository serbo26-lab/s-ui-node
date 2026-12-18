package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"gorm.io/gorm"
)

func TestCommittedSaveSurvivesRefreshFailure(t *testing.T) {
	srv, token := apiv2TestServer(t)
	config := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := config.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	db := database.GetDB()
	node := model.Node{Id: 27, Name: "test", AgentProtocol: 2, AssignmentMode: model.NodeAssignmentWhole, TemplateTargetVersion: 1}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	// Fault only the representation read, outside the write transaction.
	if err := db.Callback().Query().Before("gorm:query").Register("test:refresh", func(tx *gorm.DB) {
		if _, ok := tx.Statement.ConnPool.(*sql.DB); ok && (tx.Statement.Table == "warp_assignments" || tx.Statement.Table == "nodes") {
			tx.AddError(errors.New("synthetic read failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, path string
		values     url.Values
		table      string
	}{
		{"client", "save", url.Values{"object": {"clients"}, "action": {"new"}, "data": {`{"name":"saved-once","enable":true,"inbounds":[],"config":{},"links":[]}`}}, "clients"},
		{"group", "node-groups", url.Values{"data": {`{"node_id":27,"expected_revision":0,"groups":["group"]}`}}, "node_groups"},
	} {
		t.Run(test.name, func(t *testing.T) {
			for attempt := 0; attempt < 2; attempt++ {
				body := postSaveForm(t, srv.Client(), srv.URL+"/apiv2/"+test.path, token, test.values)
				checkSaveAttempt(t, db, test.table, body, attempt == 0)
			}
		})
	}
}

func checkSaveAttempt(t *testing.T, db *gorm.DB, table string, body Msg, firstWrite bool) {
	t.Helper()
	var count int64
	if err := db.Table(table).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("expected one durable result, got %d: %v, %s", count, err, body.Msg)
	}
	reload, _ := body.Obj.(map[string]any)
	if firstWrite {
		if !body.Success || body.Msg != "saved_refresh_required" || reload["reloadRequired"] != true {
			t.Errorf("committed save misreported: %+v", body)
		}
	} else if body.Success || reload["reloadRequired"] != nil {
		t.Error("a rejected write reported success")
	}
}

func postSaveForm(t *testing.T, client *http.Client, endpoint, token string, data url.Values) Msg {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(data.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Token", token)
	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var body Msg
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", response.StatusCode)
	}
	return body
}
