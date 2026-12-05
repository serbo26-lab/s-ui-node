package sub

import (
	"reflect"
	"testing"
)

func TestInspectClashGroupsFilters(t *testing.T) {
	raw := "proxies:\n  - {name: nl1 socks, type: socks5}\n  - {name: nl1 http, type: http}\n  - {name: 'excluded fixture', type: socks5}\nproxy-groups:\n  - {name: keep, type: select, proxies: [DIRECT]}\n  - {name: Pool, type: url-test, proxies: [keep, nl1 socks], include-all-proxies: true, filter: nl1, exclude-type: Http}\n  - {name: Excluded, type: select, proxies: [keep, DIRECT], exclude-filter: keep}\n  - {name: Remote, type: select, use: [provider]}\n  - {name: Empty, type: select, include-all-proxies: true, filter: absent, empty-fallback: REJECT}\n"
	rows, err := InspectClashGroups(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rows[1].Effective, []string{"keep", "nl1 socks", "nl1 socks"}) || !reflect.DeepEqual(rows[1].Duplicates, []string{"nl1 socks"}) {
		t.Fatalf("pool: %+v", rows[1])
	}
	if !reflect.DeepEqual(rows[2].ExcludedExplicit, []string{"keep"}) || !reflect.DeepEqual(rows[2].Effective, []string{"DIRECT"}) {
		t.Fatalf("exclude: %+v", rows[2])
	}
	if !rows[3].Incomplete || !rows[4].Fallback || !reflect.DeepEqual(rows[4].Effective, []string{"REJECT"}) {
		t.Fatal(rows)
	}
}
func TestInspectClashGroupLiteralExemption(t *testing.T) {
	raw := "proxy-groups:\n  - {name: 'keep shield', type: select, proxies: [DIRECT]}\n  - {name: 'drop shield', type: select, proxies: [DIRECT]}\n  - {name: group, type: select, proxies: ['keep shield','drop shield'], exclude-filter: '(?i)^(?!keep shield$).*(?:shield)'}\n"
	rows, err := InspectClashGroups(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rows[2].Effective, []string{"keep shield"}) || !reflect.DeepEqual(rows[2].ExcludedExplicit, []string{"drop shield"}) {
		t.Fatal(rows)
	}
}
func TestFilteredDynamicGroupExpansion(t *testing.T) {
	groups := []map[string]interface{}{
		{"name": "Legacy", "filter": "nl"},
		{"name": "Native", "filter": "nl", "include-all-proxies": true, "proxies": []string{"DIRECT"}},
		{"name": "NativeAll", "filter": "nl", "include-all": true},
	}
	resolveProxyGroupTags(groups, []string{"nl1", "de1"}, false)
	if !reflect.DeepEqual(proxyNames(groups[0]["proxies"]), []string{"nl1"}) {
		t.Fatal("legacy filter changed")
	}
	if !reflect.DeepEqual(proxyNames(groups[1]["proxies"]), []string{"DIRECT"}) || len(proxyNames(groups[2]["proxies"])) > 0 {
		t.Fatal("native filters expanded twice")
	}
}
func TestInspectUnsupportedRegexp(t *testing.T) {
	rows, err := InspectClashGroups("proxy-groups:\n  - {name: G,type: select,proxies: [DIRECT],exclude-filter: '(?<=x)y'}")
	if err != nil || len(rows) != 1 || !rows[0].Incomplete {
		t.Fatalf("unsupported filter should be incomplete: %+v %v", rows, err)
	}
}
