package sub

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"gopkg.in/yaml.v3"
)

const checksTemplate = `mode: rule
proxy-groups:
  - {name: Main, type: select, proxies: [Fast, Reserve], include-all-proxies: true}
  - {name: Fast, type: url-test, include-all-proxies: true, url: 'https://check.invalid/test', interval: 30, expected-status: 204, lazy: false, tolerance: 40}
  - {name: Reserve, type: fallback, include-all-proxies: true, url: 'https://check.invalid/test', interval: 90, expected-status: 204, lazy: false}
rules:
  - MATCH,Main
`

func setSharedChecks(t *testing.T, enabled bool) {
	t.Helper()
	raw, err := json.Marshal(service.ClashChecks{Enabled: enabled, Interval: 60, Timeout: 5000})
	requireWarpGroupOK(t, err)
	patch, err := json.Marshal(map[string]string{service.ClashChecksKey: string(raw)})
	requireWarpGroupOK(t, err)
	requireWarpGroupOK(t, (&service.SettingService{}).Save(database.GetDB(), patch))
}

func TestClashSharedChecksSubscription(t *testing.T) {
	antiProbingDB(t)
	seedWarpGroupHTTP(t, []warpHTTPCase{{"ordinary", "normal", true, true}, {"restricted", "restricted", true, false}})
	db := database.GetDB()
	requireWarpGroupOK(t, db.Model(&model.Setting{}).Where("key = ?", "subClashExt").Update("value", checksTemplate).Error)
	render := func(name string) string {
		t.Helper()
		output, _, err := (&ClashService{}).GetClash(name)
		requireWarpGroupOK(t, err)
		return *output
	}
	ordinary := render("ordinary")
	if strings.Contains(ordinary, "proxy-providers:") || PreviewClashChecks(1).Status != "off" {
		t.Fatal("enabled before first save")
	}
	setSharedChecks(t, true)
	for i, name := range []string{"ordinary", "restricted"} {
		t.Run(name, func(t *testing.T) {
			raw := render(name)
			report := PreviewClashChecks(uint(i + 1))
			var doc map[string]any
			requireWarpGroupOK(t, yaml.Unmarshal([]byte(raw), &doc))
			assertSharedProfile(t, doc, report, i == 1)
			checkConsumer(t, "MIHOMO_BIN", raw, "-t", "-f")
		})
	}
	setSharedChecks(t, false)
	if render("ordinary") != ordinary {
		t.Fatal("disabling shared checks did not restore original output")
	}
	links := externalSubTestLinks(t, []Link{{Type: "sub", Uri: "https://source.invalid/sub"}})
	requireWarpGroupOK(t, db.Model(&model.Client{}).Where("id = ?", 1).Update("links", links).Error)
	if PreviewClashChecks(1).Status != "external" || PreviewClashChecks(100).Status != "unavailable" {
		t.Fatal("preview must skip external subscriptions and missing clients")
	}
}

func assertSharedProfile(t *testing.T, doc map[string]any, report ClashCheckReport, restricted bool) {
	t.Helper()
	if report.Status != "shared" || doc["proxies"] != nil {
		t.Fatalf("expected a shared profile, got %+v", report)
	}
	provider := doc["proxy-providers"].(map[string]any)[sharedProvider].(map[string]any)
	payload := proxyGroupList(provider["payload"])
	if report.Before != 2*len(payload) || report.After != len(payload) || len(payload) == 0 || provider["type"] != "inline" {
		t.Fatal("incorrect check counts")
	}
	hc := provider["health-check"].(map[string]any)
	if hc["interval"] != 60 || hc["timeout"] != 5000 || hc["lazy"] != false || hc["expected-status"] != "204" || hc["url"] != "https://check.invalid/test" {
		t.Fatal("wrong health-check schedule")
	}
	groups := proxyGroupList(doc[groupsKey])
	if len(groups) != 4 || !slices.Equal(proxyNames(groups[0]["proxies"]), []string{"Fast", "Reserve"}) || groups[1]["tolerance"] != 40 {
		t.Fatal("lost explicit members, group settings, or WARP selector")
	}
	assertSharedWarp(t, payload, groups[3], restricted)
}

func assertSharedWarp(t *testing.T, payload []map[string]any, hop map[string]any, restricted bool) {
	t.Helper()
	found, direct := false, false
	for _, proxy := range payload {
		direct = direct || proxy["name"] == "Poland"
		if proxy[dialerKey] != nil {
			found = true
			if proxy[dialerKey] != hop["name"] || hop["hidden"] != true || hop[emptyFallbackKey] != "REJECT" {
				t.Fatal("chain no longer points at the hidden selector")
			}
		}
	}
	if !found || direct == restricted {
		t.Fatal("wrong client publication policy")
	}
}

func TestClashChecksFallbackIsAtomic(t *testing.T) {
	for _, tc := range []struct{ name, change, reason string }{
		{"url", "url: https://other.invalid", "template"},
		{"status", "expected-status: 200", "template"},
		{"lazy", "lazy: false", "template"},
		{"order", "proxies: [B, A]", "template"},
		{"nested", "proxies: [Fast, A, B]", "template"},
		{"custom fallback", "empty-fallback: B", "template"},
		{"provider", "use: [Other]", "template"},
		{"slow groups", "interval: 600", "savings"},
		{"unused proxy", "filter: ^A$, proxies: [A]", "savings"},
		{"unavailable dialer", "", "template"},
		{"rule", "", "template"},
		{"sub-rule", "", "template"},
		{"DNS", "", "template"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const group = `{type: url-test, url: https://check.invalid, interval: 100, proxies: [A, B]}`
			var first, second map[string]any
			requireWarpGroupOK(t, yaml.Unmarshal([]byte(group), &first))
			requireWarpGroupOK(t, yaml.Unmarshal([]byte(group), &second))
			first["name"], second["name"] = "Fast", "Second"
			a := map[string]any{"name": "A"}
			out := map[string]any{"proxies": []any{a, map[string]any{"name": "B"}}, groupsKey: []any{first, second}}
			switch tc.name {
			case "rule":
				out["rules"] = []any{"MATCH,A"}
			case "sub-rule":
				out["sub-rules"] = map[string]any{"extra": []any{"IP-CIDR,local,B,no-resolve"}}
			case "DNS":
				out["dns"] = map[string]any{"nameserver": []any{"https://resolver.invalid#%42"}}
			case "unavailable dialer":
				a[dialerKey] = "missing"
			default:
				requireWarpGroupOK(t, yaml.Unmarshal([]byte("{"+tc.change+"}"), &second))
				if tc.name == "unused proxy" {
					first["proxies"] = []string{"A"}
					first["filter"] = "^A$"
				}
			}
			before, _ := yaml.Marshal(out)
			report := shareClashChecks(out, service.ClashChecks{Enabled: true, Interval: 60, Timeout: 5000}, nil)
			after, _ := yaml.Marshal(out)
			if report.Status != tc.reason || !slices.Equal(before, after) {
				t.Fatalf("unexpected result %+v or partially changed template", report)
			}
		})
	}
}

func TestClashChecksCustomSources(t *testing.T) {
	for _, raw := range []string{
		"proxy-providers: {own: {type: inline}}",
		"proxies: [{name: Custom}]",
		"proxy-groups: [{name: Group}, {name: Group}]",
		"listeners: [{proxy: Direct}]",
	} {
		var out map[string]any
		requireWarpGroupOK(t, yaml.Unmarshal([]byte(raw), &out))
		if supportsSharedChecks(out) {
			t.Fatalf("unexpected conversion of %s", raw)
		}
	}
}

func TestClashChecksSparseGroups(t *testing.T) {
	var out map[string]any
	requireWarpGroupOK(t, yaml.Unmarshal([]byte(checksTemplate), &out))
	out["proxies"] = []any{map[string]any{"name": "Only"}}
	groups := proxyGroupList(out[groupsKey])
	out[groupsKey] = append(groups,
		map[string]any{"type": "select", "name": "Manual", "proxies": []string{"Main", "DIRECT"}},
		map[string]any{"type": "fallback", "name": "Empty", "filter": "^Absent$", "lazy": false, "expected-status": 204, "url": groups[1]["url"]},
	)
	requireWarpGroupOK(t, buildProxyGroups(out, []string{"Only"}, true, true, nil))
	report := shareClashChecks(out, service.ClashChecks{Enabled: true, Interval: 60, Timeout: 5000}, nil)
	groups = proxyGroupList(out[groupsKey])
	if report.Status != "shared" || report.Before != 2 || report.After != 1 || groups[4][emptyFallbackKey] != "REJECT" || groups[4]["filter"] != "^Absent$" {
		t.Fatalf("empty group no longer rejects unmatched proxies: %+v", report)
	}
	if groups[3]["use"] != nil || !slices.Equal(proxyNames(groups[3]["proxies"]), []string{"Main", "DIRECT"}) {
		t.Fatal("manual selector was modified")
	}
}

func TestClashChecksDistinctWarpSelectors(t *testing.T) {
	names := []string{"One (x)+", "One (x)+ #2", "WARP hop 1", "Chain", "Second", "Third"}
	var proxies []any
	for i, name := range names {
		proxy := map[string]any{"name": name, "type": "wireguard", "udp": true}
		if i >= 3 {
			proxy[dialerKey] = names[i%2]
		}
		proxies = append(proxies, proxy)
	}
	out := map[string]any{"proxies": proxies}
	plan := checkPlan{names: names, proxies: map[string]map[string]any{}}
	if !plan.index(out, nil) {
		t.Fatal("failed to index proxies")
	}
	payload, hops, ok := plan.payload(out)
	if !ok || len(hops) != 2 || payload[3][dialerKey] != payload[5][dialerKey] || payload[3][dialerKey] == payload[4][dialerKey] {
		t.Fatal("one selector required per referenced registration")
	}
	for i, hop := range hops {
		matched, err := service.MatchClashNames(names, hop["filter"].(string))
		if err != nil || !slices.Equal(matched, []string{names[(i+1)%2]}) || slices.Contains(names, hop["name"].(string)) {
			t.Fatal("selector matches the wrong registration or shadows an existing name")
		}
	}
}

func TestSharedChecksOrderAcrossRecoveryPairs(t *testing.T) {
	first, second := "Hop (A) #1", "Hop + [B] #2"
	chain := "Edge via Hop (A) #1"
	names := []string{"Edge", "A`B", chain}
	plan := checkPlan{
		names: names, recovery: map[string]bool{first: true, second: true},
		proxies: make(map[string]map[string]any),
	}
	for _, name := range names {
		plan.proxies[name] = map[string]any{"name": name}
	}
	members := []string{"Fast", names[0], first, names[1], second, chain}
	g := map[string]any{"type": "select", "proxies": members}
	if !plan.convertGroup(g) || !slices.Equal(proxyNames(g["proxies"]), []string{"Fast", first, second}) {
		t.Fatal("expected explicit groups alongside shared proxies")
	}
	// Match each run against the explicit members followed by provider payload,
	// the order in which Mihomo combines the two sources before sorting.
	combined := append(proxyNames(g["proxies"]), names...)
	combined = append(combined, "Edge 2", "Hop A #1", "A", "B")
	var got []string
	for _, filter := range strings.Split(g["filter"].(string), "`") {
		matches, err := service.MatchClashNames(combined, filter)
		requireWarpGroupOK(t, err)
		got = append(got, matches...)
	}
	if !slices.Equal(got, members) {
		t.Fatalf("changed combined selector order: %v", got)
	}
}

func TestSharedChecksKeepPinnedFallbackAddressable(t *testing.T) {
	plan := checkPlan{
		recovery: map[string]bool{"Hop": true},
		proxies:  map[string]map[string]any{"Pinned": {"name": "Pinned"}},
	}
	g := map[string]any{"name": "Manual", "type": "select", "proxies": []string{"Hop"}, emptyFallbackKey: "Pinned"}
	if plan.convertGroup(g) {
		t.Fatal("a proxy used as empty-fallback must stay globally addressable")
	}
}

func TestSharedChecksKeepRecoveryOnIncompatibleSchedules(t *testing.T) {
	var out map[string]any
	requireWarpGroupOK(t, yaml.Unmarshal([]byte(strings.Replace(checksTemplate, "interval: 90", "interval: 90, timeout: 900", 1)), &out))
	out["proxies"] = []any{
		map[string]any{"name": "Edge", "type": "http"},
		map[string]any{"name": "Hop", "type": "wireguard"},
		map[string]any{"name": "Chain", "type": "http", dialerKey: "Hop"},
	}
	requireWarpGroupOK(t, buildProxyGroups(out, clashProxyNames(out), true, true, nil))
	pairs := addWarpRecovery(out, map[string]bool{"Hop": true})
	groups := proxyGroupList(out[groupsKey])
	groups[2]["expected-status"] = 200
	before, err := yaml.Marshal(out)
	requireWarpGroupOK(t, err)
	settings := service.ClashChecks{Enabled: true, Interval: 60, Timeout: 5000}
	report := shareClashChecks(out, settings, pairs)
	after, err := yaml.Marshal(out)
	requireWarpGroupOK(t, err)
	if report.Status != "template" || !slices.Equal(before, after) {
		t.Fatal("incompatible group partially replaced recovery providers or subscriptions")
	}
	groups[2]["expected-status"] = 204
	groups[1]["proxies"] = []string{"Edge", "Chain"}
	groups[1]["exclude-filter"] = "^Hop$"
	out["rules"] = []any{"MATCH,Hop"}
	if result := shareClashChecks(out, settings, pairs); !result.Recovery || result.Before != 5 || result.After != 3 {
		t.Fatalf("unexpected preview for filtered recovery: %+v", result)
	}
	groups = proxyGroupList(out[groupsKey])
	if groups[1]["proxies"] != nil || groups[1]["exclude-filter"] != "^Hop$" || groups[2]["timeout"] != 900 {
		t.Fatal("lost the exclusion or the explicit group's timeout")
	}
}
