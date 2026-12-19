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

func TestOutboundImport(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(fmt.Sprintf("running_%t", running), func(t *testing.T) {
			testOutboundImport(t, running)
		})
	}
}

func newOutboundSaver(t *testing.T, engine http.Handler) func(action, data string, success bool, members ...string) string {
	t.Helper()
	admin := signIntoPanel(t, engine, "admin", "admin")
	return func(action, data string, success bool, members ...string) string {
		t.Helper()
		form := url.Values{"object": {"outbounds"}, "action": {action}, "data": {data}}
		if members != nil {
			versions, err := json.Marshal(members)
			if err != nil {
				t.Fatal(err)
			}
			form.Set("memberRevisions", string(versions))
		}
		reply := sessionResponse(t, sessionCall(engine, "/api/save", form, admin, ""), success)
		if !success || action != "import" {
			return ""
		}
		revision, _ := reply.Obj.(map[string]any)["outboundRevision"].(string)
		if revision == "" {
			t.Fatal("missing confirmation")
		}
		return revision
	}
}

func testOutboundImport(t *testing.T, running bool) {
	t.Helper()
	engine := loginEngine(t)
	live := core.NewCore()
	s := service.NewConfigService(live)
	t.Cleanup(func() { _ = live.Stop(); service.NewConfigService(nil) })
	if err := s.SettingService.SetMaintenance(!running); err != nil {
		t.Fatal(err)
	}
	if running {
		if err := live.Start([]byte(`{"log":{"level":"error"}}`)); err != nil {
			t.Fatal(err)
		}
	}
	save := newOutboundSaver(t, engine)
	const (
		old     = `{"type":"direct","tag":"Germany"}`
		germany = `{"type":"socks","tag":"Germany","server":"127.0.0.1","server_port":1}`
		france  = `{"type":"direct","tag":"France"}`
		group   = `{"type":"urltest","tag":"batch","url":"http://127.0.0.1:1/","outbounds":["Germany","France"]}`
	)
	save("new", old, true)
	save("import", germany, false)
	f := save("import", france, true)
	save("import", group, false)
	save("import", group, false, "", f)
	save("import", group, false, f)
	save("del", `"Germany"`, true)
	g := save("import", germany, true)
	save("import", group, false, f, g)
	save("del", `"France"`, true)
	save("import", group, false, g, f)
	replaced := save("import", france, true)
	save("import", group, false, g, f)
	// Keeping the tag and ID while editing the options invalidates the batch too.
	var row model.Outbound
	if err := database.GetDB().Where("tag = ?", "Germany").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	save("edit", fmt.Sprintf(`{"type":"socks","tag":"Germany","id":%d,"server":"127.0.0.1","server_port":2}`, row.Id), true)
	save("import", group, false, g, replaced)
	save("del", `"Germany"`, true)
	current := save("import", germany, true)
	// A failed change-log insert rolls back the transaction after the
	// running core has seen the group. Retrying must still be possible.
	db := database.GetDB()
	if err := db.Exec("CREATE TRIGGER reject_batch BEFORE INSERT ON changes BEGIN SELECT RAISE(ABORT, 'rejected'); END").Error; err != nil {
		t.Fatal(err)
	}
	save("import", group, false, current, replaced)
	if err := db.Exec("DROP TRIGGER reject_batch").Error; err != nil {
		t.Fatal(err)
	}
	save("import", group, true, current, replaced)
	save("import", group, false, current, replaced)
	if running != live.IsRunning() {
		t.Fatal("core state changed")
	}
	var rows []model.Outbound
	if err := database.GetDB().Where("tag IN ?", []string{"Germany", "France", "batch"}).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("expected exactly two members and a group, got %d", len(rows))
	}
}
