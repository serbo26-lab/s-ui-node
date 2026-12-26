package sub

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/warp"
	"gorm.io/gorm"
)

func srPersonalFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/personalwg/" + name)
	srTestOK(t, err)
	return string(data)
}

func srPersonalAdd(t *testing.T, c model.Client, name, config string) service.PersonalWGChange {
	t.Helper()
	db := database.GetDB()
	list, err := service.ListPersonalWG(db, c.Id)
	srTestOK(t, err)
	change := service.PersonalWGChange{ID: c.Id, Owner: list.Owner, Name: name, Config: config, Action: "save", Actor: "fixture"}
	result, err := service.SavePersonalWG(db, change)
	srTestOK(t, err)
	for _, profile := range result.Profiles {
		if profile.Name == name {
			change.ProfileID, change.Revision = profile.ID, profile.Revision
			return change
		}
	}
	t.Fatal("profile missing")
	return change
}

// These offline samples are also the byte-for-byte reference for acceptance.
// No test depends on a provider, a live endpoint or a usable key.
func TestShadowrocketPersonalWireFormat(t *testing.T) {
	for _, kind := range []string{"wg", "awg"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv("SUI_DB_FOLDER", t.TempDir())
			c, engine := srAssignedClient(t)
			before := ShadowrocketPreview(c.Id)
			rules := srRead(t, engine, before.Rules)
			change := srPersonalAdd(t, c, "SR28-"+kind, srPersonalFixture(t, kind+".conf"))
			info := ShadowrocketPreview(c.Id)
			if info.Servers != before.Servers || info.Rules != before.Rules || info.Count != 1 || info.ExperimentalAWG != (kind == "awg") || srRead(t, engine, info.Rules) != rules {
				t.Fatal("wrong preview, addresses or rules")
			}
			preview := ShadowrocketFilterPreview(c.Id, "", "")
			if len(preview.Candidates) != 1 || preview.Candidates[0].PersonalID != change.ProfileID || !preview.Candidates[0].Allowed || preview.Count != 1 {
				t.Fatalf("candidate mismatch, problem %q", preview.Problem)
			}
			if slices.Contains(preview.Issues, "personal:experimentalAWG") != (kind == "awg") {
				t.Fatal("wrong compatibility warning")
			}
			permit := srCandidateFor(t, preview, srPersonalPrefix, "direct")
			body := srRead(t, engine, info.Servers)
			if body != srPersonalFixture(t, kind+".yaml") {
				t.Fatal("unexpected subscription projection")
			}
			srLimit(t, permit)
			if srRead(t, engine, info.Servers) != body || srRead(t, engine, info.Rules) != rules {
				t.Fatal("explicit approval changed output")
			}
			public, err := json.Marshal([]any{preview, info, permit})
			srTestOK(t, err)
			check := string(public) + rules + srRead(t, engine, info.Install)
			for _, value := range []string{srFixtureKey(1), srFixtureKey(2), srFixtureKey(3), srFixtureKey(4), srFixtureKey(5), srFixtureKey(6), "0x1234", "[Interface]"} {
				if strings.Contains(check, value) {
					t.Fatal("sensitive profile value escaped the server list")
				}
			}
		})
	}
}

func srFixtureKey(n byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{n}, 32))
}

func TestShadowrocketPersonalClientAndFormatIsolation(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	c, e := srAssignedClient(t)
	second := srSeed(t, "independent")
	srAssignLinks(t, second)
	srAssignLinks(t, c, Link{Type: "external", Uri: srTestVLESS + "ws#Happ"})
	before := srOtherFormats(t, c)
	first, other := ShadowrocketPreview(c.Id), ShadowrocketPreview(second.Id)
	happ := strings.Split(first.Servers, "?")[0] + "?format=happ"
	original := srRequest(e, "GET", happ)
	if original.Code != 200 || original.Body.Len() == 0 {
		t.Fatal("invalid baseline")
	}
	cfg := srPersonalFixture(t, "wg.conf")
	srPersonalAdd(t, c, "personal", cfg)
	srExpectList(t, e, first.Servers, 200, "direct.invalid", "wg.example.invalid")
	srExpectList(t, e, other.Servers, 200)
	if srOtherFormats(t, c) != before || srRequest(e, "GET", happ).Body.String() != original.Body.String() {
		t.Fatal("personal record changed unrelated subscriptions")
	}
	srPersonalAdd(t, second, "personal", cfg)
	choice := srCandidateFor(t, ShadowrocketFilterPreview(c.Id, "", ""), srPersonalPrefix, "direct")
	peer := srCandidateFor(t, ShadowrocketFilterPreview(second.Id, "", ""), srPersonalPrefix, "direct")
	if choice.Source == peer.Source || choice.Signature == peer.Signature {
		t.Fatal("a global permission covered two different owners")
	}
	srLimit(t, choice)
	srExpectList(t, e, first.Servers, http.StatusOK, "wg.example.invalid")
	srAssertDenied(t, e, other)
	srTestOK(t, database.GetDB().Model(&c).Update("enable", false).Error)
	srAssertDenied(t, e, first)
	srTestOK(t, database.GetDB().Model(&c).Update("enable", true).Error)
	srSave(t, map[string]string{"subShadowrocket": "false"})
	srAssertDenied(t, e, first)
}

func TestShadowrocketPersonalRequiresExactApproval(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	c, e := srAssignedClient(t)
	change := srPersonalAdd(t, c, "WG", srPersonalFixture(t, "wg.conf"))
	info := ShadowrocketPreview(c.Id)
	for _, pair := range [][2]string{
		{srFixtureKey(1), srFixtureKey(9)}, {srFixtureKey(3), srFixtureKey(8)},
		{"0, 17, 255", "1, 17, 255"}, {"51820", "51821"}, {"", "renamed"},
	} {
		choice := srCandidateFor(t, ShadowrocketFilterPreview(c.Id, "", ""), srPersonalPrefix, "direct")
		srLimit(t, choice)
		srExpectList(t, e, info.Servers, 200, "wg.example.invalid")
		if pair[0] == "" {
			change.Name, change.Config = pair[1], ""
		} else {
			change.Config = strings.Replace(change.Config, pair[0], pair[1], 1)
		}
		result, err := service.SavePersonalWG(database.GetDB(), change)
		srTestOK(t, err)
		change.Revision = result.Profiles[0].Revision
		srAssertDenied(t, e, info)
		view := ShadowrocketFilterPreview(c.Id, "", "")
		next := srCandidateFor(t, view, srPersonalPrefix, "direct")
		if view.Count != 0 || !slices.Contains(view.Issues, "filter:reapprove") || next.Source != choice.Source || next.Signature == choice.Signature {
			t.Fatal("effective change did not invalidate approval")
		}
	}
}

func TestShadowrocketPersonalStaleGET(t *testing.T) {
	for _, action := range []string{"save", "delete", "add"} {
		t.Run(action, func(t *testing.T) {
			t.Setenv("SUI_DB_FOLDER", t.TempDir())
			c, e := srAssignedClient(t)
			db := database.GetDB()
			change := srPersonalAdd(t, c, "WG", srPersonalFixture(t, "wg.conf"))
			info := ShadowrocketPreview(c.Id)
			changed := false
			srTestOK(t, db.Callback().Query().After("gorm:query").Register("sr_test_edit_personal", func(tx *gorm.DB) {
				if changed || tx.Statement.Table != "warp_assignments" {
					return
				}
				changed = true
				if action == "add" {
					srPersonalAdd(t, c, "another", srPersonalFixture(t, "awg.conf"))
					return
				}
				change.Config = strings.Replace(change.Config, srFixtureKey(3), srFixtureKey(7), 1)
				if action == "delete" {
					change.Action, change.Name, change.Config = action, "", ""
				}
				_, err := service.SavePersonalWG(db, change)
				srTestOK(t, err)
			}))
			w := srRequest(e, "GET", info.Servers)
			if !changed || w.Code != http.StatusBadRequest || w.Body.String() != "Error!" {
				t.Fatal("stale response or missing edit")
			}
		})
	}
}

func TestShadowrocketPersonalCannotReplaceWarpHop(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "restricted")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	srAssignedProfile(t, c, 1)
	srSave(t, map[string]string{warp.ShadowrocketChainSetting: srLocalRule})
	info := ShadowrocketPreview(c.Id)
	srPersonalAdd(t, c, "Hop #1", srPersonalFixture(t, "awg.conf"))
	rows := srChainRows(t, e, info.Servers, 3)
	srCheckChain(t, rows[0], rows[2])
	if rows[1]["name"] == rows[2]["name"] || rows[1][srDialerProxy] != nil {
		t.Fatal("personal tunnel replaced a managed relay")
	}
	p := ShadowrocketFilterPreview(c.Id, "", "")
	direct := srCandidateFor(t, p, srPersonalPrefix, "direct")
	exit := srCandidateFor(t, p, "local.1", "exit")
	srLimit(t, direct, exit)
	srExpectList(t, e, info.Servers, 200, "2001:db8:20::1")
}

// Dropping a colliding assignment must not let an authorized "Demo-2"
// inherit an existing rule that referenced "Demo".
func TestShadowrocketPersonalSelectorChange(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	c, e := srAssignedClient(t)
	srAssignLinks(t, c, Link{Type: "external", Uri: srTestVLESS + "ws#Demo"})
	srPersonalAdd(t, c, "Demo", srPersonalFixture(t, "wg.conf"))
	info := ShadowrocketPreview(c.Id)
	view := ShadowrocketFilterPreview(c.Id, "", "")
	wg := srCandidateFor(t, view, srPersonalPrefix, "direct")
	first := srCandidateFor(t, view, "external.", "direct")
	srLimit(t, first, wg)
	srSave(t, map[string]string{"subShadowrocketConf": "[Rule]\nFINAL,Demo\n"})
	if rows := srChainRows(t, e, info.Servers, 2); rows[1]["name"] != "Demo-2" {
		t.Fatal("expected numbered personal name")
	}
	srAssignLinks(t, c)
	srAssertDenied(t, e, info)
	next := srCandidateFor(t, ShadowrocketFilterPreview(c.Id, "", ""), srPersonalPrefix, "direct")
	if next.Signature == wg.Signature {
		t.Fatal("effective selector change requires reapproval")
	}
}
