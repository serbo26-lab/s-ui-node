package sub

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestNativeIncludeFiltersUseMihomoSyntax(t *testing.T) {
	all := []string{"VPS NL", "VPS US", "WARP #1"}
	for _, test := range []struct {
		filter string
		want   []string
	}{
		{`^(?!.*WARP).*`, []string{"VPS NL", "VPS US"}},
		{`(?i)(?<=vps )nl`, []string{"VPS NL"}},
		{"NL`US", []string{"VPS NL", "VPS US"}},
	} {
		g := map[string]any{"name": "auto", "type": "url-test", "include-all": true, "filter": test.filter}
		out := map[string]any{"proxy-groups": []map[string]any{g}, "proxies": []any{
			map[string]any{"name": all[0]}, map[string]any{"name": all[1]}, map[string]any{"name": all[2]},
		}}
		resolveProxyGroupTags([]map[string]any{g}, all, true)
		if err := protectManualRoutes(out, []string{all[2]}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(proxyNames(g["proxies"]), test.want) || g["include-all"] != nil || g["include-all-providers"] != true {
			t.Fatal("native filter lost ordinary proxies", test.filter, g)
		}
	}
}

func TestNativeIncludeFilterFailurePreservesGroup(t *testing.T) {
	for _, filter := range []string{"[", `(a+)+$`} {
		g := map[string]any{"include-all-proxies": true, "filter": filter, "proxies": []string{"DIRECT"}}
		before := maps.Clone(g)
		if err := expandIncluded(g, []string{strings.Repeat("a", 10000) + "!"}); err == nil {
			t.Fatal("invalid or unbounded filter accepted")
		}
		if g["include-all-proxies"] != before["include-all-proxies"] || !slices.Equal(proxyNames(g["proxies"]), proxyNames(before["proxies"])) {
			t.Fatal("failed expansion modified group")
		}
	}
}
