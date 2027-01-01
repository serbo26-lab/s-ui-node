package sub

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

func (p *checkPlan) usesRecovery(value any) bool {
	name, _ := value.(string)
	return p.recovery[name]
}

// A recovery pair is already a global adapter. Keep its explicit references
// and its two private providers. Only ordinary proxies and chains move to Shared.
func (p *checkPlan) convertWithRecovery(g map[string]any, members []string) bool {
	var explicit, withoutPairs []string
	for _, name := range members {
		if !p.recovery[name] {
			withoutPairs = append(withoutPairs, name)
		}
		if p.proxies[name] == nil {
			explicit = append(explicit, name)
		}
	}
	if g["type"] == "fallback" || g["type"] == "url-test" {
		p.separate += len(explicit)
	}
	if len(explicit) == len(members) {
		return true
	}
	// Validate the ordinary subset using the usual schedule and filter checks.
	// Keep the group's own timers for the explicit WARP members.
	candidate := maps.Clone(g)
	if !p.convertOrdinary(candidate, withoutPairs) {
		return false
	}
	g["proxies"] = explicit
	g["use"] = candidate["use"]
	if !slices.Equal(explicit, members[:len(explicit)]) {
		filter, ok := p.orderedFilter(members)
		if !ok {
			return false
		}
		g["filter"] = filter
	}
	return true
}

// Mihomo puts explicit members before provider matches. With both sources
// present, backtick-separated filters sort the combined list by match order.
// One expression per contiguous run keeps the order within each source.
func (p *checkPlan) orderedFilter(members []string) (string, bool) {
	seen := make(map[string]bool)
	var filters []string
	for len(members) > 0 {
		explicit := p.proxies[members[0]] == nil
		n := 0
		for n < len(members) && (p.proxies[members[n]] == nil) == explicit {
			n++
		}
		run := make([]string, n)
		for i, name := range members[:n] {
			if seen[name] {
				return "", false
			}
			seen[name] = true
			run[i] = strings.ReplaceAll(regexp.QuoteMeta(name), "`", `\x60`)
		}
		filters = append(filters, `\A(?:`+strings.Join(run, "|")+`)\z`)
		members = members[n:]
	}
	return strings.Join(filters, "`"), true
}
