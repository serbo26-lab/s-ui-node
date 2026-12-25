package sub

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
)

// Infer roles from the decoded response, never from row positions or labels.
func srForwardNames(t *testing.T, rows []map[string]any) map[string]string {
	t.Helper()
	positions := map[string]int{}
	for i, row := range rows {
		positions[srString(row, "name")] = i
	}
	result := map[string]string{}
	for i, row := range rows {
		via, found := row[srDialerProxy].(string)
		if !found {
			continue
		}
		j, ok := positions[via]
		if !ok {
			t.Fatal("missing dialer target")
		}
		if j <= i {
			t.Error("expected EXIT before its HOP")
		}
		srCheckChain(t, row, rows[j])
		k := fmt.Sprintf("%s/%d/%s", row["server"], row["port"], via)
		if _, duplicate := result[k]; duplicate {
			t.Fatal("duplicate exit tuple")
		}
		result[k] = srString(row, "name")
	}
	return result
}

func TestShadowrocketExitRenameAndRecovery(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "target")
	srChainLocal(t, 2, "check")
	set := func(raw string) { srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage(raw)).Error) }
	set("[1]")
	srAssignedProfile(t, c, 1)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	urls := ShadowrocketPreview(c.Id)
	conf := srRead(t, e, urls.Rules)
	read := func(hop string) string {
		names := srForwardNames(t, srChainRows(t, e, urls.Servers, 2))
		name := names["target.invalid/443/"+hop+" #1"]
		if len(names) != 1 || name == "" {
			t.Fatal("wrong hop")
		}
		return name
	}
	a := read("Hop")
	srTestOK(t, db.Model(&model.WarpProfile{}).Where("id = 1").Update("tag", "Renamed").Error)
	if read("Renamed") != a {
		t.Error("HOP rename changed EXIT name")
	}
	data, _ := srSyntheticCredentials(t, 15)
	reg := db.Model(&model.WarpRegistration{}).Where("profile_id = 1 AND client_id = ?", c.Id)
	srTestOK(t, reg.Update("data", data).Error)
	if read("Renamed") != a {
		t.Error("registration rotation changed EXIT name")
	}
	state, err := warp.ReadStatus(db, c.Id)
	srTestOK(t, err)
	srTestOK(t, warp.QueueRevocation(db, warp.RevokeCommand{Client: c.Id, Profile: 1, Number: 1, Action: "remove", Revision: state.Entries[0].Revision}))
	srExpectList(t, e, urls.Servers, 400)
	set("[1,2]")
	srExpectList(t, e, urls.Servers, 200, "check.invalid")
	set("[1]")
	srTestOK(t, db.Model(&model.WarpRegistration{}).Where("profile_id = 1 AND client_id = ?", c.Id).Update("action", "").Error)
	if read("Renamed") != a || srRead(t, e, urls.Rules) != conf {
		t.Error("recovery changed EXIT or rules")
	}
}

func TestShadowrocketExitDuplicateLabelsAndSlots(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	for i, server := range []string{"east", "west"} {
		srChainLocal(t, uint(i+1), server)
		raw := strings.Replace(srDependencyRecord(false, server, srPlainWS), `"tag":"`+server+`"`, `"tag":"same"`, 1)
		srTestOK(t, db.Model(&model.Inbound{}).Where("id = ?", i+1).Update("out_json", json.RawMessage(raw)).Error)
	}
	srAssignedProfile(t, c, 2)
	srTestOK(t, db.Create(&ipmodel.ClientRule{ClientID: c.Id, CreatedAt: c.CreatedAt, Limit: 2}).Error)
	srTestOK(t, warp.SetIPLimitMode(db, true))
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1,2]")).Error)
	srAssignLinks(t, c, Link{Type: "external", Uri: srTestVLESS + "ws#Hop%20%231"})
	const both = `[{"profile_id":1,"inbound_id":1},{"profile_id":1,"inbound_id":2}]`
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: both})
	url := ShadowrocketPreview(c.Id).Servers
	snapshot := func(count int) map[string]string {
		rows := srChainRows(t, e, url, count)
		if rows[0]["name"] != "Hop #1" || rows[0][srDialerProxy] != nil {
			t.Fatal("independent name was displaced")
		}
		return srForwardNames(t, rows)
	}
	names := snapshot(7)
	srCheckSharedSlots(t, names)
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[2,1]")).Error)
	for k, v := range snapshot(7) {
		if names[k] != v {
			t.Error("duplicate display names swapped identities")
		}
	}
	srTestOK(t, db.Where("number = 1 AND client_id = ?", c.Id).Delete(&model.WarpRegistration{}).Error)
	for k, v := range snapshot(4) {
		if !strings.HasSuffix(k, "/Hop #2") || names[k] != v {
			t.Error("slot two was relabelled")
		}
	}
}

func srCheckSharedSlots(t *testing.T, names map[string]string) {
	t.Helper()
	if len(names) != 4 {
		t.Fatal("two exits expected on both published slots")
	}
	for _, host := range []string{"east", "west"} {
		for _, hop := range []string{"Hop #1-2", "Hop #2"} {
			if names[host+".invalid/443/"+hop] == "" {
				t.Fatal("missing shared binding")
			}
		}
	}
}

func TestShadowrocketExitSeparateProfiles(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "left")
	srChainLocal(t, 2, "right")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1,2]")).Error)
	srAssignedProfile(t, c, 1)
	options, err := json.Marshal(warp.Defaults())
	srTestOK(t, err)
	data, _ := srSyntheticCredentials(t, 2)
	srTestOK(t, db.Create(&model.WarpProfile{ID: 2, Tag: "Second", Options: options}).Error)
	srTestOK(t, db.Create(&model.WarpAssignment{ClientID: c.Id, ProfileID: 2}).Error)
	srTestOK(t, db.Create(&model.WarpRegistration{ClientID: c.Id, OwnerCreated: c.CreatedAt, ProfileID: 2, Number: 1, Data: data}).Error)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: `[{"profile_id":1,"inbound_id":1},{"profile_id":2,"inbound_id":2}]`})
	urls := ShadowrocketPreview(c.Id)
	names := srForwardNames(t, srChainRows(t, e, urls.Servers, 4))
	if len(names) != 2 || names["left.invalid/443/Hop #1"] == "" || names["right.invalid/443/Second #1"] == "" {
		t.Fatal("crossed profiles")
	}
	srTestOK(t, db.Where("profile_id = 1 AND client_id = ?", c.Id).Delete(&model.WarpRegistration{}).Error)
	only := srForwardNames(t, srChainRows(t, e, urls.Servers, 2))
	if len(only) != 1 || only["right.invalid/443/Second #1"] != names["right.invalid/443/Second #1"] {
		t.Fatal("missing profile replaced or surviving EXIT renamed")
	}
}
