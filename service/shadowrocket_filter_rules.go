package service

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

var srInlineComment = regexp.MustCompile(`[\t ]+(?:#|;|//).*$`)

// Check the effective pair before the first write, including partial API
// patches. A pre-existing conflict must not block unrelated settings or
// prevent the operator from disabling the filter.
func prepareFilterPolicy(tx *gorm.DB, patch map[string]string) (ShadowrocketFilter, error) {
	raw, policyChanged := patch[ShadowrocketFilterSetting]
	text, templateChanged := patch["subShadowrocketConf"]
	if !policyChanged && !templateChanged {
		return ShadowrocketFilter{}, nil
	}
	var policy ShadowrocketFilter
	var err error
	if policyChanged {
		policy, err = ParseShadowrocketFilter(raw)
	} else {
		policy, err = ReadShadowrocketFilter(tx)
	}
	if err != nil || !policy.Enabled {
		return policy, err
	}
	if !templateChanged {
		if err := tx.Model(&model.Setting{}).Select("value").Where("key = ?", "subShadowrocketConf").Limit(1).Scan(&text).Error; err != nil {
			return policy, err
		}
	}
	if _, err := RenderShadowrocketRules(text, ""); err != nil {
		return policy, err
	}
	if _, _, line := ShadowrocketFilterRoutes(text, nil); line != 0 {
		return policy, fmt.Errorf("%w: line %d", ErrShadowrocketFilter, line)
	}
	return policy, nil
}

type srRuleDependencies struct {
	known   map[string]bool
	groups  map[string][]string
	targets []string
}

// ShadowrocketBuiltinTargets returns a fresh set so each list can reserve
// proxy names without altering the names used by the settings validator.
func ShadowrocketBuiltinTargets() map[string]bool {
	return map[string]bool{"DIRECT": true, "PROXY": true, "REJECT": true, "REJECT-DROP": true, "REJECT-NO-DROP": true}
}

// ShadowrocketFilterRoutes reads the restricted subset without rewriting the
// template. A nonzero line identifies the first unsupported directive. Names
// provided by a particular client can only be resolved during preview or GET.
func ShadowrocketFilterRoutes(template string, known map[string]bool) (map[string][]string, []string, int) {
	if known == nil {
		known = ShadowrocketBuiltinTargets()
	}
	d := srRuleDependencies{known: known, groups: make(map[string][]string)}
	section := ""
	number := 0
	for raw := range strings.SplitSeq(template, "\n") {
		number++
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
			return nil, nil, number
		}
	}
	return d.groups, d.targets, 0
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
		member = strings.TrimSpace(member)
		if member == "" {
			return false
		}
		d.groups[name] = append(d.groups[name], member)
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
	target := strings.TrimSpace(fields[index])
	return target, target != ""
}
