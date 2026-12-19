package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
)

func TestEditorDeleteChecksTagAndID(t *testing.T) {
	engine := loginEngine(t)
	config := service.NewConfigService(&core.Core{})
	t.Cleanup(func() { service.NewConfigService(nil) })
	if err := config.SettingService.SetMaintenance(true); err != nil {
		t.Fatal(err)
	}
	admin := signIntoPanel(t, engine, "admin", "admin")
	result := sessionCall(engine, "/api/addToken", url.Values{"expiry": {"0"}}, admin, "")
	token := sessionResponse(t, result, true).Obj.(string)
	const (
		savePath  = "/api/save"
		tokenPath = "/apiv2/save"
		action    = "deleteIfCurrent"
	)
	unsupported := url.Values{"object": {"settings"}, "action": {action}, "data": {`{"id":1,"tag":"invalid"}`}}
	sessionResponse(t, sessionCall(engine, savePath, unsupported, admin, ""), false)
	db := database.GetDB()
	for _, item := range []struct{ object, kind string }{
		{"inbounds", "direct"}, {"outbounds", "direct"}, {"endpoints", "wireguard"}, {"services", "ssm-api"},
	} {
		t.Run(item.object, func(t *testing.T) {
			tag := "test-" + item.object
			rowID := func() uint {
				t.Helper()
				var id uint
				if err := db.Table(item.object).Select("id").Where("tag = ?", tag).Scan(&id).Error; err != nil {
					t.Fatal(err)
				}
				return id
			}
			changes := func() int64 {
				t.Helper()
				var n int64
				if err := db.Model(&model.Changes{}).Where("key = ?", item.object).Count(&n).Error; err != nil {
					t.Fatal(err)
				}
				return n
			}
			form := func(action, data string) url.Values {
				return url.Values{"object": {item.object}, "action": {action}, "data": {data}}
			}
			target := func(id uint, name string) string { return fmt.Sprintf(`{"id":%d,"tag":%q}`, id, name) }
			create := func(port int) uint {
				t.Helper()
				data := fmt.Sprintf(`{"type":%q,"tag":%q,"enable":true,"listen":"127.0.0.1","listen_port":%d}`, item.kind, tag, port)
				sessionResponse(t, sessionCall(engine, savePath, form("new", data), admin, ""), true)
				return rowID()
			}
			conflict := func(data string) {
				t.Helper()
				r := sessionCall(engine, savePath, form(action, data), admin, "")
				var response Msg
				if r.Code != http.StatusPreconditionFailed || json.Unmarshal(r.Body.Bytes(), &response) != nil || response.Success || response.Msg != "resource_conflict" || response.Obj != nil {
					t.Fatalf("expected resource_conflict, got status %d", r.Code)
				}
			}

			// Before the browser polls again, an API client deletes the
			// original and another row takes its tag.
			original := create(15431)
			quoted := fmt.Sprintf("%q", tag)
			sessionResponse(t, sessionCall(engine, tokenPath, form("del", quoted), nil, token), true)
			if original == 0 || rowID() != 0 {
				t.Fatal("APIV2 delete failed")
			}
			conflict(target(original, tag))
			current := create(15432)
			if current == 0 || current == original {
				t.Fatal("missing replacement")
			}
			before := changes()
			conflict(target(original, tag))
			conflict(target(current, "renamed"))
			for _, bad := range []string{quoted, `{"id":1}`, target(0, tag), `null`} {
				sessionResponse(t, sessionCall(engine, savePath, form(action, bad), admin, ""), false)
			}
			exact := form(action, target(current, tag))
			sessionResponse(t, sessionCall(engine, tokenPath, exact, nil, token), false)
			if rowID() != current || changes() != before {
				t.Fatal("rejected delete changed data or history")
			}
			sessionResponse(t, sessionCall(engine, savePath, exact, admin, ""), true)
			conflict(target(current, tag))
			if rowID() != 0 || changes() != before+1 {
				t.Fatal("expected one deletion")
			}
			var last model.Changes
			if err := db.Where("key = ?", item.object).Last(&last).Error; err != nil {
				t.Fatal(err)
			}
			if last.Action != "del" || string(last.Obj) != quoted {
				t.Fatal("legacy change history format changed")
			}
		})
	}
}
