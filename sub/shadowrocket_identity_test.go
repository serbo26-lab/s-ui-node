package sub

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"strings"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/warp"
)

// Compare the identity selected by the app, not just the set of displayed names.
func srIdentityTable(t *testing.T, rows []map[string]any) map[string]string {
	t.Helper()
	table := make(map[string]string)
	for _, p := range rows {
		name := srString(p, "name")
		if name == "" || table[name] != "" {
			t.Fatal("empty or duplicate display name")
		}
		table[name] = fmt.Sprintf("%s/%v/%s/%s", p["server"], p["port"], p["type"], srString(p, srDialerProxy))
	}
	srForwardNames(t, rows)
	return table
}

func TestShadowrocketExitAddressUpdates(t *testing.T) {
	for _, remarks := range [][2]string{{"", ""}, {"-same", "-same"}, {"-A", "-B"}, {"", "-2"}} {
		t.Run(remarks[0]+"_"+remarks[1], func(t *testing.T) {
			srCheckAddressUpdates(t, remarks)
		})
	}
}

func srCheckAddressUpdates(t *testing.T, remarks [2]string) {
	t.Helper()
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "target")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	srAssignedProfile(t, c, 2)
	srTestOK(t, db.Create(&ipmodel.ClientRule{ClientID: c.Id, CreatedAt: c.CreatedAt, Limit: 2}).Error)
	srTestOK(t, warp.SetIPLimitMode(db, true))
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	info := ShadowrocketPreview(c.Id)
	addresses := []map[string]any{
		{"server": "127.0.0.1", "server_port": 41744, "remark": remarks[0]},
		{"server": "127.0.0.1", "server_port": 41745, "remark": remarks[1]},
		{"server": "extra.invalid", "server_port": 41745, "remark": remarks[1]},
	}
	read := func(indices ...int) map[string]string {
		t.Helper()
		list := make([]map[string]any, 0, len(indices))
		for _, i := range indices {
			list = append(list, addresses[i])
		}
		raw, err := json.Marshal(list)
		srTestOK(t, err)
		srTestOK(t, db.Model(&model.Inbound{}).Where("id = 1").Update("addrs", json.RawMessage(raw)).Error)
		rows := srChainRows(t, e, info.Servers, 2+2*len(indices))
		srCheckAddressSlots(t, rows, addresses, indices)
		return srIdentityTable(t, rows)
	}
	initial := read(0, 1, 2)
	for _, subset := range [][]int{{1, 0}, {1}, {2, 1}, {0, 2, 1}, {2, 0}, {2, 1, 0}} {
		for name, target := range read(subset...) {
			if initial[name] != target {
				t.Fatal("address order or membership changed a surviving identity")
			}
		}
	}
	data, _ := srSyntheticCredentials(t, 15)
	srTestOK(t, db.Model(&model.WarpRegistration{}).Where("profile_id = 1 AND client_id = ? AND number = 1", c.Id).Update("data", data).Error)
	if !maps.Equal(read(0, 1, 2), initial) {
		t.Fatal("key rotation relabelled an address")
	}
}

func srCheckAddressSlots(t *testing.T, rows, addresses []map[string]any, indices []int) {
	t.Helper()
	for i, k := range indices {
		for slot := range 2 {
			row := rows[i*2+slot]
			if row["server"] != addresses[k]["server"] || row["port"] != addresses[k]["server_port"] || row["type"] != "vless" {
				t.Fatal("wrong endpoint")
			}
			srCheckChain(t, row, rows[2*len(indices)+slot])
		}
	}

}

func srNodeAddresses(t *testing.T, addrs []map[string]any) {
	t.Helper()
	db := database.GetDB()
	var node model.Node
	srTestOK(t, db.First(&node, 1).Error)
	var snapshot nodes.Snapshot
	srTestOK(t, json.Unmarshal(node.AppliedSnapshot, &snapshot))
	options, err := json.Marshal(map[string]any{"addresses": addrs})
	srTestOK(t, err)
	snapshot.Inbounds[0].ClientOptions = options
	raw, err := json.Marshal(snapshot)
	srTestOK(t, err)
	srTestOK(t, db.Model(&node).Update("applied_snapshot", raw).Error)
}

func TestShadowrocketExitNamespace(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srTestOK(t, db.Model(&c).Updates(map[string]any{"inbounds": json.RawMessage("[]"), "remark": ""}).Error)
	srChainNode(t, c, 1)
	info := ShadowrocketPreview(c.Id)
	label := srString(srChainRows(t, e, info.Servers, 1)[0], "name")
	srChainLocal(t, 1, "target")
	srChainLocal(t, 2, "ordinary")
	setLabel := func(id uint, host, tag string) {
		t.Helper()
		raw := strings.Replace(srDependencyRecord(false, host, srPlainWS), `"tag":"`+host+`"`, `"tag":"`+tag+`"`, 1)
		srTestOK(t, db.Model(&model.Inbound{}).Where("id = ?", id).Update("out_json", json.RawMessage(raw)).Error)
	}
	setLabel(1, "target", label)
	assign := func(ids string) {
		t.Helper()
		srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage(ids)).Error)
	}
	assign("[1]")
	srAssignedProfile(t, c, 1)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	base := srChainRows(t, e, info.Servers, 3)
	srCheckChain(t, base[1], base[2])
	original := srString(base[1], "name")
	if !strings.HasPrefix(original, label+" [EXIT ") {
		t.Fatal("test labels did not coincide")
	}
	setLabel(2, "ordinary", original)
	srNodeAddresses(t, []map[string]any{{"server": "node1.invalid", "server_port": 14443, "remark": strings.TrimPrefix(original, label)}})
	ext := func(name string) Link { return Link{Type: "external", Uri: srTestVLESS + "ws#" + url.PathEscape(name)} }
	assign("[2,1]")
	srAssignLinks(t, c, ext(original), ext(original+"-2"), ext(original+"-2-2"))
	read := func() map[string]string {
		t.Helper()
		rows := srChainRows(t, e, info.Servers, 7)
		if rows[0]["server"] != "ordinary.invalid" || rows[1]["server"] != "node1.invalid" || rows[5]["name"] != original {
			t.Fatal("standalone took an EXIT name or changed order")
		}
		for _, row := range rows[:5] {
			if row[srDialerProxy] != nil || !strings.Contains(srString(row, "name"), "[server ") {
				t.Fatal("ambiguous standalone label")
			}
		}
		srCheckChain(t, rows[5], rows[6])
		return srIdentityTable(t, rows)
	}
	before := read()
	srAssignLinks(t, c, ext(original+"-2-2"), ext(original+"-2"), ext(original))
	assign("[1,2]")
	if !maps.Equal(read(), before) {
		t.Fatal("reordering reassigned an EXIT or colliding server")
	}
	assign("[2]")
	withdrawn := srIdentityTable(t, srChainRows(t, e, info.Servers, 6))
	if withdrawn[original] != "" {
		t.Fatal("standalone captured the disappeared EXIT")
	}
	srAssignLinks(t, c)
	assign("[1]")
	rows := srChainRows(t, e, info.Servers, 3)
	if rows[1]["name"] != original {
		t.Fatal("EXIT changed after removing standalone")
	}
	srCheckChain(t, rows[1], rows[2])
}

func TestShadowrocketExitRemoteAndLocalProfiles(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "target")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	srChainNode(t, c, 1)
	srAssignedProfile(t, c, 1)
	options, err := json.Marshal(warp.Defaults())
	srTestOK(t, err)
	data, _ := srSyntheticCredentials(t, 9)
	srTestOK(t, db.Create(&model.WarpProfile{ID: 2, Tag: "Second", Options: options}).Error)
	srTestOK(t, db.Create(&model.WarpAssignment{ClientID: c.Id, ProfileID: 2}).Error)
	srTestOK(t, db.Create(&model.WarpRegistration{ClientID: c.Id, OwnerCreated: c.CreatedAt, ProfileID: 2, Number: 1, Data: data}).Error)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: `[{"profile_id":1,"inbound_id":1},{"profile_id":2,"node_id":1}]`})
	info := ShadowrocketPreview(c.Id)
	read := func(a, b string) map[string]string {
		t.Helper()
		srNodeAddresses(t, []map[string]any{{"server": a, "server_port": 443}, {"server": b, "server_port": 443}})
		rows := srChainRows(t, e, info.Servers, 5)
		srCheckChain(t, rows[0], rows[3])
		srCheckChain(t, rows[1], rows[4])
		srCheckChain(t, rows[2], rows[4])
		if rows[1]["server"] != a || rows[2]["server"] != b {
			t.Fatal("incorrect node address order")
		}
		return srIdentityTable(t, rows)
	}
	if !maps.Equal(read("a.invalid", "b.invalid"), read("b.invalid", "a.invalid")) {
		t.Fatal("node address remapped")
	}
	srTestOK(t, db.Where("profile_id = 2").Delete(&model.WarpRegistration{}).Error)
	only := srChainRows(t, e, info.Servers, 2)
	srCheckChain(t, only[0], only[1])
	if only[0]["server"] != "target.invalid" {
		t.Fatal("wrong EXIT after registration loss")
	}
}
