package sub

import "github.com/alireza0/s-ui/service"

func (l *shadowrocketList) rulesCovered(template string) bool {
	known := map[string]bool{"DIRECT": true, "PROXY": true, "REJECT": true, "REJECT-DROP": true, "REJECT-NO-DROP": true}
	for _, p := range l.Proxies {
		known[srString(p, "name")] = true
	}
	for _, p := range l.dynamic {
		delete(known, srString(p, "name"))
	}
	groups, targets, line := service.ShadowrocketFilterRoutes(template, known)
	if line != 0 || !srResolveGroups(known, groups, targets) {
		return false
	}
	l.reserveDynamicGroupNames(groups)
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
