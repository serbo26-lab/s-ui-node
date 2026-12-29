package sub

import (
	"net/http"
	"net/http/httptest"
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
