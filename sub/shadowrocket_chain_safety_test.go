package sub

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"gorm.io/gorm"
)

// Change state after the first read, before the handler's final access check.
// A response must not publish the old direct route or a withdrawn hop.
func TestShadowrocketChainConcurrentEdit(t *testing.T) {
	for _, tc := range []string{"require-hop", "withdraw-hop", "detach-profile", "rename-profile", "change-unrelated", "change-clash-only"} {
		t.Run(tc, func(t *testing.T) {
			srCheckConcurrentEdit(t, tc)
		})
	}
}

func srCheckConcurrentEdit(t *testing.T, tc string) {
	t.Helper()
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "target")
	if tc == "change-unrelated" {
		srChainLocal(t, 2, "other")
	}
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	srAssignedProfile(t, c, 1)
	if tc != "require-hop" {
		srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	}
	url := ShadowrocketPreview(c.Id).Servers
	status, err := warp.ReadStatus(db, c.Id)
	srTestOK(t, err)
	done := false
	srTestOK(t, db.Callback().Query().After("gorm:query").Register("sr_test_state_change", func(tx *gorm.DB) {
		if done || tx.Statement.Table != "warp_registrations" {
			return
		}
		done = true
		srEditChainState(t, tc, c.Id, status)
	}))
	res := srRequest(e, "GET", url)
	if !done {
		t.Fatal("state change did not run")
	}
	expected := 400
	switch tc {
	case "change-unrelated", "change-clash-only", "rename-profile":
		expected = 200
	}
	if res.Code != expected {
		t.Fatalf("first render HTTP %d, want %d", res.Code, expected)
	}
	if tc == "withdraw-hop" || tc == "detach-profile" {
		srExpectList(t, e, url, 400)
		return
	}
	rows := srChainRows(t, e, url, 2)
	srCheckChain(t, rows[0], rows[1])
}

func srEditChainState(t *testing.T, tc string, clientID uint, status warp.Status) {
	t.Helper()
	db := database.GetDB()
	switch tc {
	case "require-hop":
		srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	case "withdraw-hop":
		srTestOK(t, warp.QueueRevocation(db, warp.RevokeCommand{Client: clientID, Profile: 1, Number: 1, Action: "remove", Revision: status.Entries[0].Revision}))
	case "detach-profile":
		srTestOK(t, db.Where("client_id = ?", clientID).Delete(&model.WarpAssignment{}).Error)
	case "rename-profile":
		srTestOK(t, db.Model(&model.WarpProfile{}).Where("id = 1").Update("tag", "New hop").Error)
	case "change-unrelated":
		srSave(t, map[string]string{warp.ShadowrocketChainSetting: `[{"profile_id":1,"inbound_id":1},{"profile_id":1,"inbound_id":2}]`})
	case "change-clash-only":
		srTestOK(t, warp.SaveChains(db, srLocalRule))
	}
}

// A per-client setting must not turn an incompatible original target into a
// supported one. The list also cannot silently drop required WS parameters.
func TestShadowrocketChainLossyOptions(t *testing.T) {
	for _, tc := range []struct{ name, source, client string }{
		{"nested-tls", srPlainWS + `,"tls":{"enabled":true,"enabled":false}`, ""},
		{"nested-ws", `"transport":{"type":"grpc","type":"ws"}`, ""},
		{"nested-headers", `"transport":{"type":"ws","headers":{"Host":"a.invalid","Host":"b.invalid"}}`, ""},
		{"drop-tls", srPlainWS + `,"tls":{"enabled":true}`, `"tls":{"enabled":false}`},
		{"change-transport", `"transport":{"type":"grpc"}`, srPlainWS},
		{"drop-udp", srPlainWS + `,"network":"udp"`, `"network":"tcp"`},
		{"drop-packet", srPlainWS + `,"packet_encoding":"xudp"`, `"packet_encoding":""`},
		{"drop-flow", srPlainWS + `,"flow":"xtls-rprx-vision"`, `"flow":""`},
		{"ws-path-array", `"transport":{"type":"ws","path":["/required"]}`, ""},
		{"ws-headers-type", `"transport":{"type":"ws","headers":"required"}`, ""},
		{"ws-header-object", `"transport":{"type":"ws","headers":{"Host":{"value":"ws.invalid"}}}`, ""},
		{"ws-early-data", `"transport":{"type":"ws","max_early_data":1.5}`, ""},
		{"duplicate-client-chain", srPlainWS, `"chain":"must","chain":""`},
		{"duplicate-client-protocol", srPlainWS, `"chain":"must"},"vless":{"chain":""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var l shadowrocketList
			l.chains = newSRChainPlan([]warp.ShadowrocketTarget{{ProfileID: 1, InboundID: 1}})
			in := model.Inbound{Id: 1, Type: "vless", Enable: true, Addrs: json.RawMessage("[]"), OutJson: json.RawMessage(srDependencyRecord(false, "lab", tc.source))}
			cfg := json.RawMessage(`{"vless":{` + tc.client + `}}`)
			if !json.Valid(cfg) || !json.Valid(in.OutJson) {
				t.Fatal("invalid fixture")
			}
			l.inbound(&in, &model.Client{Config: cfg}, "")
			if len(l.Proxies) != 0 || len(l.chains.pending) != 0 || !l.conversionFailed || len(l.issues) != 1 {
				t.Errorf("accepted incompatible chain or lost rejection: %v", l.issues)
			}
		})
	}
}

func TestShadowrocketChainPreservesWS(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "target")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	srAssignedProfile(t, c, 1)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	opts := `"network":"tcp","transport":{"type":"ws","path":"/feed?x=1","headers":{"Host":["lab.invalid"],"X-Lab":"abc"},"max_early_data":256,"early_data_header_name":"Test"}`
	raw := json.RawMessage(srDependencyRecord(false, "target", opts))
	srTestOK(t, db.Model(&model.Inbound{}).Where("id = 1").Update("out_json", raw).Error)
	info := ShadowrocketPreview(c.Id)
	rows := srChainRows(t, e, info.Servers, 2)
	srCheckChain(t, rows[0], rows[1])
	ws, _ := rows[0]["ws-opts"].(map[string]any)
	h, _ := ws["headers"].(map[string]any)
	if ws["path"] != "/feed?x=1" || h["Host"] != "lab.invalid" || h["X-Lab"] != "abc" || ws["max-early-data"] != 256 || ws["early-data-header-name"] != "Test" {
		t.Fatal("WS options changed")
	}
	if !slices.Equal(info.Issues, []string{}) {
		t.Fatal("unexpected preview issue")
	}
}
