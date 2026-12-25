package sub

import (
	"regexp"
	"strings"
)

// Only in restricted mode. Check dependencies without serializing or
// rewriting the operator's template. Ambiguous or external routing sources
// require a separate approval model and cannot enter a limited subscription.
var srInlineComment = regexp.MustCompile(`[\t ]+(?:#|;|//).*$`)

func (l *shadowrocketList) rulesCovered(template string) bool {
	known := map[string]bool{"DIRECT": true, "PROXY": true, "REJECT": true, "REJECT-DROP": true, "REJECT-NO-DROP": true}
	for _, p := range l.Proxies {
		known[srString(p, "name")] = true
	}
	for _, p := range l.dynamic {
		delete(known, srString(p, "name"))
	}
	routes := srRuleDependencies{known: known, groups: make(map[string][]string)}
	if !routes.read(template) || !srResolveGroups(known, routes.groups, routes.targets) {
		return false
	}
	l.reserveDynamicGroupNames(routes.groups)
	return true
}

// Remote feed labels are not references. They may change after approval and
// must not collide with a selector, including its numbered alternatives.
func (l *shadowrocketList) reserveDynamicGroupNames(groups map[string][]string) {
	if len(l.dynamic) == 0 {
		return
	}
	for name := range groups {
		l.names[name] = true
	}
	for _, proxy := range l.dynamic {
		if _, exists := groups[srString(proxy, "name")]; exists {
			l.reserveName(proxy)
		}
	}
}

type srRuleDependencies struct {
	known   map[string]bool
	groups  map[string][]string
	targets []string
}

func (d *srRuleDependencies) read(template string) bool {
	section := ""
	for _, raw := range strings.FieldsFunc(template, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "//") {
			continue
		}
		line = strings.TrimSpace(srInlineComment.ReplaceAllString(line, ""))
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		if !d.accept(section, line) {
			return false
		}
	}
	return true
}

func (d *srRuleDependencies) accept(section, line string) bool {
	switch section {
	case "general":
		return srSimpleGeneral(line)
	case "rule":
		policy, ok := srRequiredTarget(line)
		if ok {
			d.targets = append(d.targets, policy)
		}
		return ok
	case "proxy group":
		return d.addSelector(line)
	default:
		return false
	}
}

func (d *srRuleDependencies) addSelector(line string) bool {
	name, body, ok := strings.Cut(line, "=")
	name = strings.TrimSpace(name)
	parts := strings.Split(body, ",")
	if !ok || name == "" || d.known[name] || d.groups[name] != nil || len(parts) < 2 || !strings.EqualFold(strings.TrimSpace(parts[0]), "select") {
		return false
	}
	for _, member := range parts[1:] {
		d.groups[name] = append(d.groups[name], strings.TrimSpace(member))
	}
	return true
}

func srSimpleGeneral(line string) bool {
	k, _, ok := strings.Cut(line, "=")
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "update-url", "dns-server", "fallback-dns-server", "proxy-dns-server", "dns-direct-system", "private-ip-answer",
		"skip-proxy", "tun-excluded-routes", "bypass-system", "ipv6", "prefer-ipv6", "icmp-auto-reply",
		"udp-policy-not-supported-behaviour", "close-if-proxy-chain-missing":
		return true
	}
	return false
}

func srRequiredTarget(line string) (string, bool) {
	fields := strings.Split(line, ",")
	index := 2
	switch strings.ToUpper(strings.TrimSpace(fields[0])) {
	case "FINAL":
		index = 1
	case "DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "DOMAIN-WILDCARD", "USER-AGENT", "URL-REGEX", "IP-CIDR", "IP-CIDR6", "IP-ASN", "DST-PORT", "GEOIP":
	default:
		return "", false
	}
	if len(fields) <= index {
		return "", false
	}
	for _, flag := range fields[index+1:] {
		switch strings.ToLower(strings.TrimSpace(flag)) {
		case "no-resolve", "extended-matching", "pre-matching":
		default:
			return "", false
		}
	}
	return strings.TrimSpace(fields[index]), true
}

// Only configured members are eligible. Resolve nested selectors in linear
// time and reject cycles, missing members and names reused by a proxy.
func srResolveGroups(known map[string]bool, groups map[string][]string, targets []string) bool {
	refs := make(map[string][]string)
	remaining := make(map[string]int)
	var ready []string
	for name, members := range groups {
		for _, member := range members {
			if known[member] {
				continue
			}
			if groups[member] == nil {
				return false
			}
			remaining[name]++
			refs[member] = append(refs[member], name)
		}
		if remaining[name] == 0 {
			ready = append(ready, name)
		}
	}
	srMarkResolved(known, refs, remaining, ready)
	return srAllTargetsResolved(known, groups, targets)
}

func srMarkResolved(known map[string]bool, refs map[string][]string, remaining map[string]int, ready []string) {
	for len(ready) > 0 {
		name := ready[0]
		ready = ready[1:]
		known[name] = true
		for _, parent := range refs[name] {
			remaining[parent]--
			if remaining[parent] == 0 {
				ready = append(ready, parent)
			}
		}
	}
}

func srAllTargetsResolved(known map[string]bool, groups map[string][]string, targets []string) bool {
	for name := range groups {
		if !known[name] {
			return false
		}
	}
	for _, target := range targets {
		if !known[target] {
			return false
		}
	}
	return true
}
