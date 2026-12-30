package service

import (
	"fmt"
	"strings"
	"testing"
)

func TestClashTemplateCycles(t *testing.T) {
	const pair = "proxy-groups: [{name: A, proxies: [B]}, {name: B, proxies: [A]}]"
	const placeholder = "proxy-groups: [{name: A, proxies: [all]}, {name: all, proxies: [A]}]"
	const extra = "proxy-groups: [{name: A, proxies: [B, C]}, {name: B, proxies: [A]}, {name: C, proxies: [B]}]"
	cases := []struct {
		name, before, after     string
		oldAll, newAll, blocked bool
	}{
		{"self", "", "proxy-groups: [{name: A, proxies: [A]}]", false, false, true},
		{"pair", "", pair, false, false, true},
		{"dynamic", "", "proxy-groups: [{name: A, proxies: [node, Proxy], use: [A]}]", false, false, false},
		{"becomes group", "proxy-groups: [{name: A, proxies: [B]}]", pair, false, false, true},
		{"expand", "", placeholder, false, true, false},
		{"switch off", placeholder, placeholder, true, false, true},
		{"switch on", placeholder, placeholder, false, true, false},
		{"merged source", "", "shared: &base {proxies: [B]}\nproxy-groups: [{name: A, <<: *base}, {name: B, proxies: [A]}]", false, false, true},
		{"merged group", "", "proxy-groups: [{name: A, proxies: [B]}, {name: A, proxies: [DIRECT]}, {name: B, proxies: [A]}]", false, false, true},
		{"filtered", "", "proxy-groups: [{name: A, proxies: [B], exclude-filter: '^B$'}, {name: B, proxies: [A]}]", false, false, false},
		{"filter keeps group", "", "proxy-groups: [{name: A, proxies: [B], exclude-filter: '^other$'}, {name: B, proxies: [A]}]", false, false, true},
		{"old", pair, pair + "\nmode: rule", false, false, false},
		{"repair", pair, "proxy-groups: [{name: A, proxies: [DIRECT]}]", false, false, false},
		{"partial repair", extra, pair, false, false, false},
		{"additional cycle", pair, extra, false, false, true},
		{"new cycle with same names", pair, "proxy-groups: [{name: A, proxies: [B, A]}, {name: B, proxies: [A]}]", false, false, true},
		{"disjoint local groups", "", "proxy-groups: [{name: A, proxies: [B, C]}, {name: B, proxies: [C]}, {name: C, proxies: [DIRECT]}]", false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkNewGroupCycles(tc.before, tc.after, tc.oldAll, tc.newAll)
			if (err == errClashGroupCycle) != tc.blocked {
				t.Fatalf("expected blocked=%t, got %v", tc.blocked, err)
			}
		})
	}
}

func TestClashLongGroupChain(t *testing.T) {
	var b strings.Builder
	b.WriteString("proxy-groups:\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&b, "  - {name: G%d, proxies: [G%d]}\n", i, i+1)
	}
	if err := checkNewGroupCycles("", b.String(), false, false); err != nil {
		t.Fatal(err)
	}
	b.WriteString("  - {name: G2000, proxies: [G0]}\n")
	if err := checkNewGroupCycles("", b.String(), false, false); err != errClashGroupCycle {
		t.Fatalf("missed long cycle: %v", err)
	}
}
