package sub

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gopkg.in/yaml.v3"
)

const localTraffic = "SUB-RULE,(AND,((NETWORK,TCP),(IN-TYPE,HTTP))),LAN"

// A dialer and its exit can be published independently of the direct
// node. Filter destinations per client, including inside the sub-rule.
func TestClashRoutingPerClient(t *testing.T) {
	antiProbingDB(t)
	cases := []warpHTTPCase{
		{"ordinary", "normal", true, true},
		{"restricted", "restricted", true, false},
		{"no-profile", "normal", false, true},
		{"neither", "restricted", false, false},
	}
	seedWarpGroupHTTP(t, cases)
	prefix, _, ok := strings.Cut(warpGroupTemplate, "rules:\n")
	if !ok {
		t.Fatal("missing fixture rules")
	}
	template := prefix + `rule-providers:
  Local:
    type: inline
    behavior: ipcidr
    payload: [127.0.0.0/8]
sub-rules:
  LAN:
    - RULE-SET,Local,DIRECT,no-resolve
    - DOMAIN,direct.example.test,Poland
    - DOMAIN,chain.example.test,Poland via Russia
    - "DOMAIN,tunnel.example.test,Russia #1"
    - MATCH,REJECT
rules:
  - ` + localTraffic + `
  - MATCH,Rules
`
	requireWarpGroupOK(t, database.GetDB().Model(&model.Setting{}).Where("key = ?", "subClashExt").Update("value", template).Error)
	router, path := antiProbingSubEngine(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wr := httptest.NewRecorder()
			router.ServeHTTP(wr, httptest.NewRequest(http.MethodGet, path+tc.name+"?format=clash", nil))
			if wr.Code != http.StatusOK {
				t.Fatalf("HTTP %d", wr.Code)
			}
			assertClientRouting(t, wr.Body.Bytes(), tc)
			t.Run("Mihomo", func(t *testing.T) { checkConsumer(t, "MIHOMO_BIN", wr.Body.String(), "-t", "-f") })
		})
	}
}

func assertClientRouting(t *testing.T, data []byte, tc warpHTTPCase) {
	t.Helper()
	var doc struct {
		Rules   []string
		Tables  map[string][]string                   `yaml:"sub-rules"`
		Sources map[string]struct{ Payload []string } `yaml:"rule-providers"`
	}
	requireWarpGroupOK(t, yaml.Unmarshal(data, &doc))
	if !slices.Equal(doc.Rules, []string{localTraffic, "MATCH,Rules"}) || !slices.Equal(doc.Sources["Local"].Payload, []string{"127.0.0.0/8"}) {
		t.Fatalf("main rules or inline set changed: %v", doc)
	}
	want := []string{"RULE-SET,Local,DIRECT,no-resolve"}
	if tc.direct {
		want = append(want, "DOMAIN,direct.example.test,Poland")
	}
	if tc.tunnel {
		want = append(want, "DOMAIN,chain.example.test,Poland via Russia", "DOMAIN,tunnel.example.test,Russia #1")
	}
	want = append(want, "MATCH,REJECT")
	if got := doc.Tables["LAN"]; !slices.Equal(got, want) {
		t.Fatalf("LAN = %q, want %q", got, want)
	}
}

// A router can classify LAN traffic without looking up processes on a
// remote device. UID is only valid on the Linux and Android builds of Mihomo.
func TestMihomoRouterRules(t *testing.T) {
	initSettings(t, model.Setting{Key: "subClashNoDefGrp", Value: "true"})
	rules := []string{
		"AND,((SRC-IP-CIDR,192.0.2.0/24),(NETWORK,UDP),(IN-TYPE,TUN/TPROXY)),DIRECT",
		"SRC-PORT,1024-65535/53,DIRECT",
		"IN-NAME,lan/guest,DIRECT",
		"IN-USER,example/guest,REJECT",
		"IN-PORT,7890/7891,REJECT",
		"DSCP,8-12/46,DIRECT",
		"REMATCH-NAME,office,DIRECT",
		"PROCESS-NAME-WILDCARD,example*,REJECT",
		"PROCESS-PATH-REGEX,^/opt/test[0-9]{1,2}$,DIRECT",
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "android" {
		rules = append(rules, "UID,1000/1002-1005,REJECT")
	}
	rules = append(rules, "MATCH,REJECT")
	raw, err := yaml.Marshal(map[string]any{"mode": "rule", "rules": rules})
	requireWarpGroupOK(t, err)
	result, err := (&ClashService{}).ConvertToClashMeta(&[]map[string]any{}, string(raw))
	requireWarpGroupOK(t, err)
	var doc struct{ Rules []string }
	requireWarpGroupOK(t, yaml.Unmarshal([]byte(result), &doc))
	if !slices.Equal(doc.Rules, rules) {
		t.Fatalf("router rules changed: %q", doc.Rules)
	}
	t.Run("Mihomo", func(t *testing.T) { checkConsumer(t, "MIHOMO_BIN", result, "-t", "-f") })
}

// Option names are legal proxy and group names. Their position, not their
// spelling, determines whether a rule references a client-specific target.
func TestClashOptionNamedTargets(t *testing.T) {
	initSettings(t, model.Setting{Key: "subClashNoDefGrp", Value: "true"})
	const template = `proxy-groups:
  - {name: no-resolve, type: select, proxies: [REJECT]}
rules:
  - AND,((NETWORK,TCP),(IN-TYPE,HTTP)),no-resolve
  - DOMAIN-REGEX,^test[0-9]{1,2}$,src
  - IP-CIDR,192.0.2.0/24,no-resolve,src
  - SUB-RULE,(NETWORK,TCP),Sub
  - MATCH,DIRECT
sub-rules:
  Sub:
    - NETWORK,UDP,src
    - PROCESS-PATH-REGEX,^/opt/test{1,2}$,no-resolve
    - MATCH,REJECT
`
	for _, available := range []bool{false, true} {
		var proxies []map[string]any
		if available {
			proxies = append(proxies, map[string]any{"tag": "src", "type": "http", "server": "proxy.example", "server_port": 80})
		}
		raw, err := (&ClashService{}).ConvertToClashMeta(&proxies, template)
		requireWarpGroupOK(t, err)
		var doc struct {
			Rules []string
			Sub   map[string][]string `yaml:"sub-rules"`
		}
		requireWarpGroupOK(t, yaml.Unmarshal([]byte(raw), &doc))
		want := []string{"AND,((NETWORK,TCP),(IN-TYPE,HTTP)),no-resolve"}
		var sub []string
		if available {
			want = append(want, "DOMAIN-REGEX,^test[0-9]{1,2}$,src")
			sub = append(sub, "NETWORK,UDP,src")
		}
		want = append(want, "IP-CIDR,192.0.2.0/24,no-resolve,src", "SUB-RULE,(NETWORK,TCP),Sub", "MATCH,DIRECT")
		sub = append(sub, "PROCESS-PATH-REGEX,^/opt/test{1,2}$,no-resolve", "MATCH,REJECT")
		if !slices.Equal(doc.Rules, want) || !slices.Equal(doc.Sub["Sub"], sub) {
			t.Errorf("available=%v: rules %q, sub-rules %q", available, doc.Rules, doc.Sub["Sub"])
		}
		t.Run("Mihomo", func(t *testing.T) { checkConsumer(t, "MIHOMO_BIN", raw, "-t", "-f") })
	}
}

func TestClashTargetPositions(t *testing.T) {
	for rule, want := range map[string]string{
		"OR,((NETWORK,TCP),(NETWORK,UDP)),src":  "src",
		"NOT,((NETWORK,TCP)),no-resolve":        "no-resolve",
		"PROCESS-NAME-REGEX,^a{2,4}$,SRC":       "SRC",
		"RULE-SET,Local,src,no-resolve":         "src",
		"IP-CIDR,192.0.2.0/24,DIRECT,noresolve": "noresolve",
		"FUTURE,payload,src":                    "",
		"FUTURE,field,with,commas,Proxy,src":    "Proxy",
		"AND,invalid":                           "",
	} {
		if got := clashRuleTarget(rule); got != want {
			t.Errorf("%s: got %q, want %q", rule, got, want)
		}
	}
	plan := checkPlan{proxies: map[string]map[string]any{"src": {}}}
	if !plan.directTarget([]any{"DOMAIN-REGEX,^a{1,2}$,src"}) || plan.directTarget([]any{"GEOIP,private,DIRECT,src"}) {
		t.Error("shared checks confused a direct proxy reference with an option")
	}
}

func TestClashNumberedSelection(t *testing.T) {
	initSettings(t, model.Setting{Key: "subClashNoDefGrp", Value: "true"})
	const template = `proxy-providers:
  External:
    type: inline
    payload:
      - {name: src, type: http, server: provider.example, port: 80}
proxies:
  - {name: "src #1", type: http, server: literal.example, port: 80}
proxy-groups:
  - {name: Manual, type: select, proxies: [DIRECT, src], default-selected: src}
  - {name: Filtered, type: select, proxies: [DIRECT, src], exclude-filter: "^src", default-selected: src}
  - {name: AutoFill, type: select, include-all-proxies: true, default-selected: src}
  - {name: Literal, type: select, proxies: [DIRECT, "src #1"], default-selected: "src #1"}
  - {name: Explicit, type: select, proxies: [src, "src #3"], default-selected: "src #3"}
  - {name: Mixed, type: select, proxies: [DIRECT, src], use: [External], default-selected: src}
rules:
  - IP-CIDR,192.0.2.0/24,src,no-resolve
  - AND,((NETWORK,TCP),(IN-TYPE,HTTP)),src
  - MATCH,Manual
`
	svc := ClashService{owners: clashOwners{{node: 1, nodeLabel: "src"}, {node: 1, nodeLabel: "src"}}}
	out := []map[string]any{
		{"type": "http", "tag": "one", "server": "one.example", "server_port": 80},
		{"type": "http", "tag": "two", "server": "two.example", "server_port": 80},
	}
	raw, err := svc.ConvertToClashMeta(&out, template)
	requireWarpGroupOK(t, err)
	var doc map[string]any
	requireWarpGroupOK(t, yaml.Unmarshal([]byte(raw), &doc))
	want := map[string]string{
		"Manual": "src #2", "Filtered": "src", "AutoFill": "src #2",
		"Literal": "src #1", "Explicit": "src #3", "Mixed": "src",
	}
	for _, g := range proxyGroupList(doc[groupsKey]) {
		name := g["name"].(string)
		if got := g["default-selected"]; got != want[name] {
			t.Errorf("group %s: got %v, want %q", name, got, want[name])
		}
		delete(want, name)
	}
	if len(want) != 0 {
		t.Errorf("missing groups: %v", want)
	}
	rules := []string{"IP-CIDR,192.0.2.0/24,src #2,no-resolve", "AND,((NETWORK,TCP),(IN-TYPE,HTTP)),src #2", "MATCH,Manual"}
	if !slices.Equal(proxyNames(doc["rules"]), rules) {
		t.Errorf("rules: %v", doc["rules"])
	}
	t.Run("Mihomo", func(t *testing.T) { checkConsumer(t, "MIHOMO_BIN", raw, "-t", "-f") })
}

func TestClashRuleProviderDownloadProxy(t *testing.T) {
	initSettings(t, model.Setting{Key: "subClashNoDefGrp", Value: "true"})
	const template = `proxies:
  - {name: "West #1", type: http, server: literal.example, port: 80}
rule-providers:
  West:
    type: http
    behavior: domain
    url: https://example.test/West
    proxy: West
    payload: [example.test]
  Exact: {type: http, behavior: domain, url: https://example.test/exact, proxy: "West #3"}
  Other: {type: http, behavior: domain, url: https://example.test/other, proxy: West2}
  Default: {type: http, behavior: domain, url: https://example.test/default}
  Local: {type: file, behavior: domain, path: ./local.yaml, proxy: West}
rules:
  - RULE-SET,West,REJECT
  - MATCH,DIRECT
`
	for count, want := range []string{"West", "West", "West #2"} {
		svc := ClashService{}
		var out []map[string]any
		for i := 0; i < count; i++ {
			svc.owners = append(svc.owners, clashOwner{node: 1, nodeLabel: "West"})
			out = append(out, map[string]any{"type": "http", "tag": []string{"one", "two"}[i], "server": "west.example", "server_port": 80})
		}
		raw, err := svc.ConvertToClashMeta(&out, template)
		requireWarpGroupOK(t, err)
		var doc struct {
			Sources map[string]map[string]any `yaml:"rule-providers"`
			Rules   []string
		}
		requireWarpGroupOK(t, yaml.Unmarshal([]byte(raw), &doc))
		for key, expected := range map[string]any{"West": want, "Exact": "West #3", "Other": "West2", "Default": nil, "Local": "West"} {
			if got := doc.Sources[key]["proxy"]; got != expected {
				t.Errorf("%d exits, %s: got %v, want %v", count, key, got, expected)
			}
		}
		if doc.Sources["West"]["url"] != "https://example.test/West" || !slices.Equal(doc.Rules, []string{"RULE-SET,West,REJECT", "MATCH,DIRECT"}) {
			t.Errorf("%d exits: provider name, URL or rules changed", count)
		}
	}
}
