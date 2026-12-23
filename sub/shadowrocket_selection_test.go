package sub

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
)

// The first experimental generator also used this exact name for an
// independent row. Reusing it for the EXIT can inherit the wrong cached route.
func TestShadowrocketExitCachedSelections(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "target")
	srChainLocal(t, 2, "check")
	srChainLocal(t, 3, "other")
	set := func(raw string) { srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage(raw)).Error) }
	set("[1,2]")
	srAssignedProfile(t, c, 1)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	uri := ShadowrocketPreview(c.Id).Servers
	mixed := srChainRows(t, e, uri, 3)
	srCheckChain(t, mixed[1], mixed[2])
	name := srString(mixed[1], "name")
	title, _, ok := strings.Cut(name, " [EXIT ")
	if !ok {
		t.Fatal("missing EXIT marker")
	}
	old := title + " [EXIT 805047e81623]"
	if name == old {
		t.Error("an ambiguous legacy name can transfer a cached direct route to EXIT")
	}
	collision := func(label string) string {
		t.Helper()
		set("[1,2]")
		srAssignLinks(t, c, Link{Type: "external", Uri: srTestVLESS + "ws#" + url.PathEscape(label)})
		rows := srChainRows(t, e, uri, 4)
		direct := srString(rows[1], "name")
		if rows[0]["server"] != "check.invalid" || rows[1]["server"] != "direct.invalid" || rows[1][srDialerProxy] != nil || rows[2]["name"] != name || rows[2]["server"] != "target.invalid" || direct == label || direct == name {
			t.Error("unexpected alias, route or order in the mixed list")
		}
		srCheckChain(t, rows[2], rows[3])
		return srRead(t, e, uri)
	}
	for _, label := range []string{name, old, old + "-2", title + " via Hop #1", title + " via Hop #1-2"} {
		srAssignLinks(t, c)
		set("[1,2]")
		srChainRows(t, e, uri, 3)
		afterMixed := collision(label)
		srAssignLinks(t, c)
		set("[3]")
		srTestOK(t, db.Where("client_id = ?", c.Id).Delete(&model.WarpAssignment{}).Error)
		srExpectList(t, e, uri, 200, "other.invalid")
		srTestOK(t, db.Create(&model.WarpAssignment{ClientID: c.Id, ProfileID: 1}).Error)
		if collision(label) != afterMixed {
			t.Fatal("previous list affected the handler output")
		}
	}
}

func TestShadowrocketExitRoleChange(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "target")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	srAssignedProfile(t, c, 1)
	uri := ShadowrocketPreview(c.Id).Servers
	read := func(rule string) string {
		t.Helper()
		srSave(t, map[string]string{warp.ShadowrocketChainSetting: rule})
		rows := srChainRows(t, e, uri, 2)
		if rule == "[]" {
			if rows[0][srDialerProxy] != nil {
				t.Fatal("direct target still linked")
			}
		} else {
			srCheckChain(t, rows[0], rows[1])
		}
		return srString(rows[0], "name")
	}
	direct := read("[]")
	via := read(srLocalRule)
	if direct == via || read("[]") != direct || read(srLocalRule) != via {
		t.Fatal("direct and dependent roles must have distinct stable names")
	}
	override := func(port int) string {
		t.Helper()
		raw, err := json.Marshal([]map[string]any{{"server": "target.invalid", "server_port": port}})
		srTestOK(t, err)
		srTestOK(t, db.Model(&model.Inbound{}).Where("id = 1").Update("addrs", json.RawMessage(raw)).Error)
		return read(srLocalRule)
	}
	if override(443) != via || override(444) == via || override(443) != via {
		t.Error("name must follow the effective endpoint, including the default")
	}
}
