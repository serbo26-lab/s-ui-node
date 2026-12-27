package sub

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
)

// Independent bindings must survive reopening the native SQLite snapshot.
// Use different local targets so swapping the two formats cannot pass.
func TestShadowrocketChainSnapshot(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "first")
	srChainLocal(t, 2, "second")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1,2]")).Error)
	srAssignedProfile(t, c, 1)
	const clashBinding = `[{"profile_id":1,"inbound_id":2}]`
	srTestOK(t, warp.SaveChains(db, clashBinding))
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	choices := ShadowrocketFilterPreview(c.Id, "", "")
	exit := srCandidateFor(t, choices, "local.1", "exit")
	hop := srCandidateFor(t, choices, "warp.1", "hop")
	srLimit(t, exit, hop)

	urls := ShadowrocketPreview(c.Id)
	rows := srChainRows(t, e, urls.Servers, 2)
	srCheckChain(t, rows[0], rows[1])
	if rows[0]["server"] != "first.invalid" {
		t.Fatal("wrong Shadowrocket target")
	}
	list := srRead(t, e, urls.Servers)
	rules := srRead(t, e, urls.Rules)
	clash, _, err := (&ClashService{}).GetClash(c.Name)
	srTestOK(t, err)
	body, err := database.GetDb("")
	srTestOK(t, err)
	pool, err := db.DB()
	srTestOK(t, err)
	srTestOK(t, pool.Close())
	srTestOK(t, os.WriteFile(config.GetDBPath(), body, 0600))
	srTestOK(t, database.InitDB(config.GetDBPath()))

	reopened := database.GetDB()
	router, _ := antiProbingSubEngine(t)
	got := ShadowrocketPreview(c.Id)
	if got.Servers != urls.Servers || got.Rules != urls.Rules ||
		srRead(t, router, urls.Servers) != list || srRead(t, router, urls.Rules) != rules {
		t.Fatal("snapshot changed the filtered subscription")
	}
	binding, err := warp.ChainSettings(reopened)
	srTestOK(t, err)
	after, _, err := (&ClashService{}).GetClash(c.Name)
	srTestOK(t, err)
	if binding != clashBinding || *after != *clash {
		t.Fatal("snapshot changed the independent Clash binding or document")
	}

	srTestOK(t, reopened.Where("client_id = ?", c.Id).Delete(&model.WarpAssignment{}).Error)
	srExpectList(t, router, urls.Servers, http.StatusBadRequest)
}
