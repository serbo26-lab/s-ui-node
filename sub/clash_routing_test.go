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
