package sub

import (
	"slices"
	"testing"
)

func TestClashExplicitEmptyFallback(t *testing.T) {
	for _, tc := range []struct {
		name, fallback string
		members, want  []string
	}{
		{"legacy", "", []string{"Missing"}, []string{"West", "East"}},
		{"deny", "REJECT", []string{"Missing"}, []string{"REJECT"}},
		{"direct", "DIRECT", []string{"Missing"}, []string{"DIRECT"}},
		{"available", "East", []string{"Missing"}, []string{"East"}},
		{"missing fallback", "Other", []string{"Missing"}, []string{"REJECT"}},
		{"empty", "REJECT", nil, []string{"REJECT"}},
		{"retained", "REJECT", []string{"Missing", "West"}, []string{"West"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			group := map[string]any{"name": "Choice", "type": "select", "proxies": tc.members}
			if tc.fallback != "" {
				group[emptyFallbackKey] = tc.fallback
			}
			output := map[string]any{groupsKey: []map[string]any{group}, "proxies": []any{map[string]any{"name": "West"}, map[string]any{"name": "East"}}}
			if err := buildProxyGroups(output, []string{"West", "East"}, true, false, nil); err != nil {
				t.Fatal(err)
			}
			got := proxyNames(group["proxies"])
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
