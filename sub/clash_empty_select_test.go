package sub

import (
	"slices"
	"testing"
)

func TestClashEmptySelectorWithManualRoutes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		option    string
		value     any
		providers map[string]any
		want      []string
	}{
		{"filter", "proxies", []string{}, nil, []string{"REJECT"}},
		{"native proxies", "include-all-proxies", true, nil, []string{"REJECT"}},
		{"native all", "include-all", true, nil, []string{"REJECT"}},
		{"no providers", "include-all-providers", true, nil, []string{"REJECT"}},
		{"empty providers", "include-all-providers", true, map[string]any{}, []string{"REJECT"}},
		{"dynamic", "include-all-providers", true, map[string]any{"remote": map[string]any{"type": "inline"}}, nil},
		{"named", "use", []string{"remote"}, map[string]any{"remote": map[string]any{"type": "inline"}}, nil},
		{"concrete", "proxies", []string{"South"}, nil, []string{"South"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			north := map[string]any{"name": "North", "type": "select", "filter": "^North", tc.option: tc.value}
			out := map[string]any{groupsKey: []map[string]any{north}, "proxy-providers": tc.providers, "proxies": []any{map[string]any{"name": "South"}, map[string]any{"name": "mobile #1"}}}
			if err := buildProxyGroups(out, []string{"South", "mobile #1"}, false, true, []string{"mobile #1"}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(proxyNames(north["proxies"]), tc.want) || north["filter"] != "^North" {
				t.Errorf("after protection: %v", north)
			}
			for _, g := range proxyGroupList(out[groupsKey]) {
				if g["name"] == "Auto" && !slices.Equal(proxyNames(g["proxies"]), []string{"South"}) {
					t.Error("automatic group changed")
				}
			}
		})
	}
}

func TestClashEmptyProviderMapCannotSupplyGroup(t *testing.T) {
	g := map[string]any{"name": "North", "type": "select", "include-all-providers": true}
	out := map[string]any{groupsKey: []map[string]any{g}, "proxy-providers": map[string]any{}}
	if err := buildProxyGroups(out, []string{"South"}, false, true, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(proxyNames(g["proxies"]), []string{"REJECT"}) {
		t.Error("no provider available")
	}
}
