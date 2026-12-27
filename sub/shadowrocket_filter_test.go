package sub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/warp"
	"gorm.io/gorm"
)

func srPolicyJSON(t *testing.T, enabled bool, rules ...service.ShadowrocketPermit) string {
	t.Helper()
	if rules == nil {
		rules = []service.ShadowrocketPermit{}
	}
	data, err := json.Marshal(service.ShadowrocketFilter{Version: 1, Enabled: enabled, Allow: rules})
	srTestOK(t, err)
	return string(data)
}
func srLimit(t *testing.T, rules ...service.ShadowrocketPermit) {
	t.Helper()
	srSave(t, map[string]string{service.ShadowrocketFilterSetting: srPolicyJSON(t, true, rules...)})
}

func srCandidateFor(t *testing.T, info ShadowrocketFilterInfo, source, role string) service.ShadowrocketPermit {
	t.Helper()
	for _, row := range info.Candidates {
		if strings.HasPrefix(row.Rule.Source, source) && row.Rule.Role == role {
			return row.Rule
		}
	}
	t.Fatalf("missing candidate %s %s, problem %q, issues %v", source, role, info.Problem, info.Issues)
	return service.ShadowrocketPermit{}
}

func TestShadowrocketFilterEmptyAndIndependentFormats(t *testing.T) {
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "first")
	srChainLocal(t, 2, "second")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1,2]")).Error)
	srAssignLinks(t, c, Link{Type: "external", Uri: srTestVLESS + "ws#Happ"})
	urls := ShadowrocketPreview(c.Id)
	before := srRead(t, e, urls.Servers)
	rules := srRead(t, e, urls.Rules)
	control := srOtherFormats(t, c)
	happ := strings.Split(urls.Servers, "?")[0] + "?format=happ"
	readHapp := func() string {
		res := srRequest(e, "GET", happ)
		if res.Code != http.StatusOK || res.Body.Len() == 0 {
			t.Fatal("missing Happ response")
		}
		return res.Body.String()
	}
	originalHapp := readHapp()
	p := ShadowrocketFilterPreview(c.Id, "", "")
	choice := srCandidateFor(t, p, "local.2", "direct")
	if p.Count != 3 || choice.Transport != "ws" || choice.TLS != "none" || choice.Protocol != "vless" {
		t.Fatal("wrong descriptors")
	}
	srLimit(t)
	srAssertDenied(t, e, urls)
	if got := ShadowrocketPreview(c.Id); got.Problem != "emptyFilter" || got.Servers != "" || got.Count != 0 || got.Excluded != 3 {
		t.Fatal("links survived enabled empty list")
	}
	draft := ShadowrocketFilterPreview(c.Id, srPolicyJSON(t, true, choice), "")
	if draft.Count != 1 || draft.Excluded != 2 {
		t.Fatal("draft preview mismatch")
	}
	srAssertDenied(t, e, urls)
	srLimit(t, choice)
	srExpectList(t, e, urls.Servers, 200, "second.invalid")
	if srRead(t, e, urls.Rules) != rules || ShadowrocketPreview(c.Id).Servers != urls.Servers || srOtherFormats(t, c) != control || readHapp() != originalHapp {
		t.Fatal("other formats, addresses or rules changed")
	}
	srSave(t, map[string]string{"subShadowrocketConf": "[Rule]\nFINAL,Missing\n"})
	srCheckUnresolvedRoute(t, c)
	srAssertDenied(t, e, urls)
	srSave(t, map[string]string{"subShadowrocketConf": "[Rule]\nFINAL,PROXY\n"})
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	srAssertDenied(t, e, urls)
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1,2]")).Error)
	srSave(t, map[string]string{service.ShadowrocketFilterSetting: srPolicyJSON(t, false, choice)})
	if srRead(t, e, urls.Servers) != before {
		t.Fatal("disabled policy changed YAML")
	}
}

func srCheckUnresolvedRoute(t *testing.T, c model.Client) {
	t.Helper()
	if info := ShadowrocketFilterPreview(c.Id, "", ""); info.Count != 0 || !slices.Contains(info.Issues, "rules:filter.target") {
		t.Fatal("unresolved route was not reported")
	}
	if got := ShadowrocketPreview(c.Id); got.Problem != "filterRules" || got.Servers != "" {
		t.Fatal("active client misdiagnosed for unresolved route")
	}
}

func TestShadowrocketFilterPreviewUsesUnsavedRoutes(t *testing.T) {
	c, handler := srIntegratedGroup(t, false)
	srAssignedProfile(t, c, 1)
	url := ShadowrocketPreview(c.Id).Servers
	draft := &ShadowrocketDraft{Template: "[Rule]\nFINAL,PROXY", Chains: srNodeOnly, WarpOnly: "[]"}
	rows := PreviewShadowrocketDraft(c.Id, "", "", draft)
	exit := srCandidateFor(t, rows, "node.1.1", "exit")
	hop := srCandidateFor(t, rows, "warp.1", "hop")
	policy := srPolicyJSON(t, true, exit, hop)
	if view := PreviewShadowrocketDraft(c.Id, policy, "", draft); view.Count != 2 {
		t.Fatal("draft chain was not evaluated")
	}
	draft.Template = "[Rule]\nFINAL,Missing"
	if view := PreviewShadowrocketDraft(c.Id, policy, "", draft); view.Count != 0 || !slices.Contains(view.Issues, "rules:filter.target") {
		t.Fatal("draft template was ignored")
	}
	srCandidateFor(t, ShadowrocketFilterPreview(c.Id, "", ""), "node.1.1", "direct")
	srExpectList(t, handler, url, 200, "node1.invalid", warp.Defaults().Server)
}

func TestShadowrocketFilterResetRequiresNewApproval(t *testing.T) {
	c, handler := srIntegratedGroup(t, false)
	s := &service.SettingService{}
	db := database.GetDB()
	_, err := s.GetSecret()
	srTestOK(t, err)
	srTestOK(t, db.Model(&model.Setting{}).Where("key = ?", "secret").Update("value", strings.Repeat("x", 32)).Error)
	permit := srCandidateFor(t, ShadowrocketFilterPreview(c.Id, "", ""), "node.", "direct")
	srLimit(t, permit)
	url := ShadowrocketPreview(c.Id).Servers
	srExpectList(t, handler, url, 200, "node1.invalid")
	srTestOK(t, s.ResetSettings())
	_, err = s.GetSecret()
	srTestOK(t, err)
	srSave(t, map[string]string{"subURI": "https://list.invalid/sub/", "subShadowrocket": "true", "subShadowrocketConf": "[Rule]\nFINAL,PROXY\n"})
	view := ShadowrocketFilterPreview(c.Id, "", "")
	if view.Count != 0 || !slices.Contains(view.Issues, "filter:reapprove") || ShadowrocketPreview(c.Id).Problem != "reapprove" {
		t.Fatalf("stale approval was not diagnosed: %d %v %q", view.Count, view.Issues, ShadowrocketPreview(c.Id).Problem)
	}
	srExpectList(t, handler, url, 400)
	srLimit(t, srCandidateFor(t, view, "node.", "direct"))
	srExpectList(t, handler, url, 200, "node1.invalid")
}

func TestShadowrocketFilterMandatoryPairs(t *testing.T) {
	c, e := srIntegratedGroup(t, false)
	db := database.GetDB()
	srAssignedProfile(t, c, 1)
	urls := ShadowrocketPreview(c.Id)
	before := ShadowrocketFilterPreview(c.Id, "", "")
	direct := srCandidateFor(t, before, "node.1.1", "direct")
	srSave(t, map[string]string{warp.ShadowrocketWarpOnlyChainSetting: srNodeOnly})
	srLimit(t, direct)
	srExpectList(t, e, urls.Servers, 200, "node1.invalid")
	srEnableWarpOnly(t)
	srAssertDenied(t, e, urls)
	preview := ShadowrocketFilterPreview(c.Id, "", "")
	exit := srCandidateFor(t, preview, "node.1.1", "exit")
	hop := srCandidateFor(t, preview, "warp.1", "hop")
	alone := srCandidateFor(t, preview, "warp.1", "standalone")
	srLimit(t, exit, alone)
	srExpectList(t, e, urls.Servers, 200, warp.Defaults().Server)
	srCheckWireGuardKeepalive(t, srChainRows(t, e, urls.Servers, 1)[0], 25)
	if !slices.Contains(ShadowrocketPreview(c.Id).Issues, "node.1:filter.hop") {
		t.Fatal("missing hop reason")
	}
	srLimit(t, hop)
	srExpectList(t, e, urls.Servers, 400)
	srLimit(t, exit, hop)
	rows := srChainRows(t, e, urls.Servers, 2)
	srCheckChain(t, rows[0], rows[1])
	srCheckWireGuardKeepalive(t, rows[1], 25)
	data, _ := srSyntheticCredentials(t, 8)
	srTestOK(t, db.Model(&model.WarpRegistration{}).Where("profile_id = ?", 1).Update("data", json.RawMessage(data)).Error)
	next := srChainRows(t, e, urls.Servers, 2)
	srCheckChain(t, next[0], next[1])
	if next[0]["name"] != rows[0]["name"] || next[1]["private-key"] == rows[1]["private-key"] {
		t.Fatal("credential rotation not reflected")
	}
	srSave(t, map[string]string{warp.ShadowrocketWarpOnlyChainSetting: "[]", service.ShadowrocketFilterSetting: srPolicyJSON(t, false)})
	srExpectList(t, e, urls.Servers, 200, warp.Defaults().Server)
}

func TestShadowrocketFilterProviderIdentity(t *testing.T) {
	c, e := srAssignedClient(t)
	var calls atomic.Int32
	var content atomic.Value
	content.Store(srTestVLESS + "ws&path=%2Fa#same\n" + srTestHY2)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, content.Load()) }))
	defer feed.Close()
	source := Link{Type: "sub", Uri: feed.URL + "/opaque-source"}
	srAssignLinks(t, c, source)
	urls := ShadowrocketPreview(c.Id)
	srLimit(t)
	view := ShadowrocketFilterPreview(c.Id, "", "")
	if len(view.Sources) != 1 || view.Count != 0 || calls.Load() != 0 {
		t.Fatal("saved preview fetched blocked source")
	}
	srAssertDenied(t, e, urls)
	if calls.Load() != 0 {
		t.Fatal("empty policy fetched blocked source")
	}
	key := view.Sources[0].Source
	info := ShadowrocketFilterPreview(c.Id, "", key)
	permit := srCandidateFor(t, info, "sub.", "direct")
	raw, err := json.Marshal(info)
	srTestOK(t, err)
	if strings.Contains(string(raw), "opaque-source") || strings.Contains(string(raw), "00000000-0000") || calls.Load() != 1 || permit.Source != key {
		t.Fatal("unsafe provider inspection")
	}
	srLimit(t, permit)
	if got := ShadowrocketPreview(c.Id); got.Deferred != 1 || got.Count != 0 || got.Servers != urls.Servers {
		t.Fatal("wrong deferred count")
	}
	srRead(t, e, urls.Rules)
	if srRequest(e, "HEAD", urls.Servers).Code != 200 || calls.Load() != 1 {
		t.Fatal("HEAD or rules fetched a provider")
	}
	srExpectList(t, e, urls.Servers, 200, "direct.invalid")
	for _, changed := range []string{srTestVLESS + "ws&path=%2Fb#same", srTestVLESS + "ws&path=%2Fa&security=tls&sni=direct.invalid#same", srTestVLESS + "grpc#same", strings.Replace(srTestVLESS, "direct.invalid", "different.invalid", 1) + "ws&path=%2Fa#same", srTestHY2} {
		content.Store(changed)
		srExpectList(t, e, urls.Servers, 400)
	}
	content.Store(srTestVLESS + "ws&path=%2Fa#renamed")
	srAssignLinks(t, c, Link{Type: "external", Uri: srTestHY2}, source)
	srExpectList(t, e, urls.Servers, 200, "direct.invalid")
	prior := calls.Load()
	source.Uri += "-other"
	srAssignLinks(t, c, source)
	srExpectList(t, e, urls.Servers, 400)
	if calls.Load() != prior {
		t.Fatal("changed source reached network")
	}
}

func TestShadowrocketFilterStaleResponse(t *testing.T) {
	for _, what := range []string{"enable", "disable", "inbound", "template"} {
		t.Run(what, func(t *testing.T) {
			srCheckStaleFilterResponse(t, what)
		})
	}
}

func srCheckStaleFilterResponse(t *testing.T, what string) {
	t.Helper()
	c, e := srAssignedClient(t)
	db := database.GetDB()
	srChainLocal(t, 1, "first")
	srTestOK(t, db.Model(&c).Update("inbounds", json.RawMessage("[1]")).Error)
	path := ShadowrocketPreview(c.Id).Servers
	if what != "enable" {
		srLimit(t, srCandidateFor(t, ShadowrocketFilterPreview(c.Id, "", ""), "local.1", "direct"))
	}
	changed := false
	srTestOK(t, db.Callback().Query().After("gorm:query").Register("sr_after_assembly", func(tx *gorm.DB) {
		if changed || tx.Statement.Table != "warp_assignments" {
			return
		}
		changed = true
		switch what {
		case "enable":
			srLimit(t)
		case "disable":
			srSave(t, map[string]string{service.ShadowrocketFilterSetting: srPolicyJSON(t, false)})
		case "inbound":
			srTestOK(t, db.Model(&model.Inbound{}).Where("id = ?", 1).Update("enable", false).Error)
		case "template":
			srSave(t, map[string]string{"subShadowrocketConf": "[Rule]\nFINAL,REJECT\n"})
		}
	}))
	res := srRequest(e, "GET", path)
	if !changed || res.Code != 400 || res.Body.String() != "Error!" {
		t.Fatalf("stale render returned %d", res.Code)
	}
}

func TestShadowrocketFilteredRuleDependencies(t *testing.T) {
	list := shadowrocketList{Proxies: []map[string]any{{"name": "A"}}}
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{"[Rule]\nIP-CIDR,198.51.100.1/32,A,no-resolve\nFINAL,PROXY", true},
		{"[Proxy Group]\r\nAll = select,A,DIRECT\r\n[Rule]\r\nFINAL,All", true},
		{"[Rule]\nFINAL,Missing", false},
		{"[Proxy Group]\nA1 = select,A2\nA2 = select,A1\n[Rule]\nFINAL,A1", false},
		{"[Proxy]\nB=direct\n[Rule]\nFINAL,B", false},
		{"[Rule]\nRULE-SET,https://source.invalid,PROXY", false},
	} {
		if list.rulesCovered(tc.text) != tc.ok {
			t.Fatal("wrong dependency decision")
		}
	}
}

func TestShadowrocketFilterExternalPreservesOrigin(t *testing.T) {
	c, e := srIntegratedGroup(t, false)
	alias := Link{Type: "external", Uri: strings.Replace(srTestVLESS, "direct.invalid:443", "node1.invalid:14443", 1) + "ws&path=%2Fdemo#copy"}
	other := Link{Type: "external", Uri: srTestHY2}
	srAssignLinks(t, c, alias, other)
	urls := ShadowrocketPreview(c.Id)
	permit := srCandidateFor(t, ShadowrocketFilterPreview(c.Id, "", ""), "external.", "direct")
	srLimit(t, permit)
	srExpectList(t, e, urls.Servers, 200, "node1.invalid")
	srAssignLinks(t, c, other, alias)
	srExpectList(t, e, urls.Servers, 200, "node1.invalid")
	changed := alias
	changed.Uri += "-other"
	srAssignLinks(t, c, changed)
	srAssertDenied(t, e, urls)
	srAssignLinks(t, c, alias)
	srEnableWarpOnly(t)
	srAssertDenied(t, e, urls)
}

func TestShadowrocketFilterStableRouteNames(t *testing.T) {
	c, e := srAssignedClient(t)
	a := Link{Type: "external", Uri: srTestVLESS + "ws#same"}
	b := Link{Type: "external", Uri: strings.Replace(srTestVLESS, "direct.invalid", "other.invalid", 1) + "ws#same"}
	srAssignLinks(t, c, a, b)
	urls := ShadowrocketPreview(c.Id)
	before := srChainRows(t, e, urls.Servers, 2)
	rows := ShadowrocketFilterPreview(c.Id, "", "").Candidates
	if len(rows) != 2 {
		t.Fatal("missing candidates")
	}
	srLimit(t, rows[1].Rule)
	after := srChainRows(t, e, urls.Servers, 1)
	if after[0]["name"] != before[1]["name"] {
		t.Fatal("discarded alias changed routing identity")
	}
	srSave(t, map[string]string{"subShadowrocketConf": "[Rule]\nFINAL," + srString(before[0], "name") + "\n"})
	srAssertDenied(t, e, urls)
}

func TestShadowrocketFilterDynamicTarget(t *testing.T) {
	c, e := srAssignedClient(t)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, srTestVLESS+"ws#dynamic") }))
	defer feed.Close()
	srAssignLinks(t, c, Link{Type: "sub", Uri: feed.URL})
	urls := ShadowrocketPreview(c.Id)
	source := ShadowrocketFilterPreview(c.Id, "", "").Sources[0].Source
	srLimit(t, srCandidateFor(t, ShadowrocketFilterPreview(c.Id, "", source), "sub.", "direct"))
	name := srString(srChainRows(t, e, urls.Servers, 1)[0], "name")
	srSave(t, map[string]string{"subShadowrocketConf": "[Rule]\nFINAL," + name + "\n"})
	srAssertDenied(t, e, urls)
}

func TestShadowrocketFilterEndpointCompatibility(t *testing.T) {
	if srEndpoint("пример.рф", 443) != "xn--e1afmkfd.xn--p1ai:443" {
		t.Fatal("unusable IDN candidate")
	}
	c, _ := srAssignedClient(t)
	srAssignLinks(t, c, Link{Type: "external", Uri: strings.Replace(srTestVLESS, "direct.invalid", "invalid..example", 1) + "ws#bad"}, Link{Type: "external", Uri: srTestHY2})
	info := ShadowrocketFilterPreview(c.Id, "", "")
	if len(info.Candidates) != 1 || info.Candidates[0].Rule.Protocol != "hysteria2" {
		t.Fatal("one malformed endpoint affects other candidates")
	}
}

func TestShadowrocketFilterSharedExternalSource(t *testing.T) {
	first, engine := srAssignedClient(t)
	second := srSeed(t, "second-assigned")
	link := Link{Type: "external", Uri: srTestVLESS + "ws#shared"}
	srAssignLinks(t, first, link)
	srAssignLinks(t, second, link)
	secondURL := ShadowrocketPreview(second.Id).Servers
	permit := srCandidateFor(t, ShadowrocketFilterPreview(first.Id, "", ""), "external.", "direct")
	srLimit(t, permit)
	srExpectList(t, engine, secondURL, 200, "direct.invalid")
	srAssignLinks(t, second, Link{Type: "external", Uri: srTestHY2})
	srExpectList(t, engine, secondURL, 400)
}

func TestShadowrocketFilterSharedProvider(t *testing.T) {
	first, engine := srAssignedClient(t)
	second := srSeed(t, "second-provider")
	var calls atomic.Int32
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, srTestVLESS+"ws#shared")
	}))
	defer feed.Close()
	link := Link{Type: "sub", Uri: feed.URL + "/shared"}
	srAssignLinks(t, first, link)
	srAssignLinks(t, second, link)
	secondURL := ShadowrocketPreview(second.Id).Servers
	source := ShadowrocketFilterPreview(first.Id, "", "").Sources[0].Source
	srLimit(t, srCandidateFor(t, ShadowrocketFilterPreview(first.Id, "", source), "sub.", "direct"))
	srExpectList(t, engine, secondURL, 200, "direct.invalid")
	prior := calls.Load()
	link.Uri += "-different"
	srAssignLinks(t, second, link)
	srExpectList(t, engine, secondURL, 400)
	if calls.Load() != prior {
		t.Fatal("an unapproved URL was fetched")
	}
}

func TestShadowrocketFilterDynamicGroupName(t *testing.T) {
	c, engine := srAssignedClient(t)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, srTestVLESS+"ws#RouteGroup")
	}))
	defer feed.Close()
	srAssignLinks(t, c, Link{Type: "sub", Uri: feed.URL})
	url := ShadowrocketPreview(c.Id).Servers
	source := ShadowrocketFilterPreview(c.Id, "", "").Sources[0].Source
	srLimit(t, srCandidateFor(t, ShadowrocketFilterPreview(c.Id, "", source), "sub.", "direct"))
	srSave(t, map[string]string{"subShadowrocketConf": "[Proxy Group]\nRouteGroup=select,DIRECT\nRouteGroup-2=select,DIRECT\n[Rule]\nFINAL,RouteGroup\n"})
	rows := srChainRows(t, engine, url, 1)
	if got := srString(rows[0], "name"); got == "RouteGroup" || got == "RouteGroup-2" {
		t.Fatal("dynamic server collides with configured selector", got)
	}
}
