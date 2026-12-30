package sub

import (
	"fmt"
	"slices"
	"strings"
)

// Keep provisional tags until the client-specific list is complete. Only
// managed node entries are numbered. Their peers can include a literal "#1".
type nodeLabels map[string]nodeLabel

type nodeLabel struct {
	name string
	// For a numbered WARP registration keep "via Profile #N" together.
	via string
}

func (label nodeLabel) full() string { return label.name + label.via }

func (labels nodeLabels) number(tags []string, taken map[string]bool) map[string]string {
	counts := make(map[string]int)
	for _, tag := range tags {
		if label := labels[tag].full(); label != "" {
			counts[label]++
		}
	}
	next := make(map[string]int)
	renamed := make(map[string]string)
	for i, tag := range tags {
		label, ok := labels[tag]
		if !ok || (counts[tag] == 1 && tag == label.full()) {
			continue
		}
		name := label.allocate(next, taken)
		renamed[tag] = name
		tags[i] = name
	}
	return renamed
}

func (label nodeLabel) allocate(next map[string]int, taken map[string]bool) string {
	base := label.full()
	for {
		next[base]++
		name := fmt.Sprintf("%s #%d%s", label.name, next[base], label.via)
		if !taken[name] {
			taken[name] = true
			return name
		}
	}
}

// A template can still target a node by its bare name. Only that exact
// reference follows the first entry. Never infer ownership from a suffix.
func (labels nodeLabels) aliases(renamed map[string]string) map[string]string {
	first := map[string]string{}
	for tag, name := range renamed {
		if tag == labels[tag].full() {
			first[tag] = name
		}
	}
	return first
}

func renameField(row map[string]any, key string, names map[string]string) {
	name, _ := row[key].(string)
	if replacement := names[name]; replacement != "" {
		row[key] = replacement
	}
}

func renameJSONTargets(template map[string]any, names map[string]string) {
	renameField(template, "final", names)
	rules, _ := template["rules"].([]any)
	for _, item := range rules {
		rule, _ := item.(map[string]any)
		renameField(rule, "outbound", names)
	}
}

func renameClashTargets(output map[string]any, names map[string]string) {
	if len(names) == 0 {
		return
	}
	for _, proxy := range proxyGroupList(output["proxies"]) {
		renameField(proxy, dialerKey, names)
	}
	// Mihomo resolves a download proxy by its final name at fetch time.
	// A missing route must never silently become a direct download.
	providers, _ := output["rule-providers"].(map[string]any)
	for _, entry := range providers {
		provider, _ := entry.(map[string]any)
		if provider["type"] == "http" {
			renameField(provider, "proxy", names)
		}
	}
	for _, group := range proxyGroupList(output[groupsKey]) {
		members, _ := group["proxies"].([]any)
		for i, member := range members {
			if name, ok := member.(string); ok && names[name] != "" {
				members[i] = names[name]
			}
		}
		renameField(group, emptyFallbackKey, names)
	}
	renameRuleTargets(output["rules"], names)
	subRules, _ := output["sub-rules"].(map[string]any)
	for _, rules := range subRules {
		renameRuleTargets(rules, names)
	}
}

// A selector may gain or lose members during per-client filtering. Only
// follow an exact node alias that survived in this group. Providers can
// supply the original name at runtime, so leave their selections alone.
func resolveClashSelections(output map[string]any, aliases map[string]string) {
	if len(aliases) == 0 {
		return
	}
	providers := hasClashProviders(output)
	for _, group := range proxyGroupList(output[groupsKey]) {
		if group["type"] != "select" || hasNativeSources(group, providers) {
			continue
		}
		selected, _ := group["default-selected"].(string)
		members, _ := group["proxies"].([]string)
		if name := aliases[selected]; name != "" && slices.Contains(members, name) && !slices.Contains(members, selected) {
			group["default-selected"] = name
		}
	}
}

func renameRuleTargets(raw any, names map[string]string) {
	rules, _ := raw.([]any)
	for i, item := range rules {
		rule, ok := item.(string)
		if !ok {
			continue
		}
		fields := strings.Split(rule, ",")
		index := clashTargetIndex(fields)
		if index < 0 {
			continue
		}
		if replacement := names[strings.TrimSpace(fields[index])]; replacement != "" {
			fields[index] = replacement
			rules[i] = strings.Join(fields, ",")
		}
	}
}
