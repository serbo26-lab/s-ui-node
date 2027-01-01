package sub

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/service"
)

const (
	proxyProvidersKey = "proxy-providers"
	sharedProvider    = "Shared"
)

// The preview contains no client names, routes, or credentials.
type ClashCheckReport struct {
	Status   string `json:"status"`
	Before   int    `json:"before,omitempty"`
	After    int    `json:"after,omitempty"`
	Recovery bool   `json:"recovery,omitempty"`
}

// Preview only saved client data. Never follow a remote subscription URL on
// behalf of the settings screen or return a rendered profile to the browser.
func PreviewClashChecks(id uint) ClashCheckReport {
	unavailable := ClashCheckReport{Status: "unavailable"}
	client, err := subscriptionClient(id)
	if err != nil {
		return unavailable
	}
	var links []Link
	if len(client.Links) > 0 && json.Unmarshal(client.Links, &links) != nil {
		return unavailable
	}
	for _, link := range links {
		if link.Type == "sub" {
			return ClashCheckReport{Status: "external"}
		}
	}
	inbounds, err := subscriptionInbounds(client)
	if err != nil {
		return unavailable
	}
	report := unavailable
	renderer := ClashService{checks: &report}
	if _, _, err = renderer.renderClash(client, inbounds); err != nil {
		return unavailable
	}
	return report
}

func supportsSharedChecks(out map[string]any) bool {
	for _, key := range []string{proxyProvidersKey, "tunnels", "listeners", "script"} {
		if out[key] != nil {
			return false
		}
	}
	if len(proxyGroupList(out["proxies"])) > 0 {
		return false
	}
	seen := map[string]bool{}
	for _, g := range proxyGroupList(out[groupsKey]) {
		name, _ := g["name"].(string)
		if seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

type checkTarget struct {
	url    string
	status string
	lazy   bool
}

type checkPlan struct {
	recovery map[string]bool
	separate int
	settings service.ClashChecks
	names    []string
	proxies  map[string]map[string]any
	checked  map[string]bool
	target   checkTarget
	count    int
	rate     float64
}

// Plan against the final, client-specific names, after filtering and WARP-only
// removal. Commit the new maps only once every reference has been checked.
func shareClashChecks(out map[string]any, settings service.ClashChecks, recovery map[string]bool) ClashCheckReport {
	skip := ClashCheckReport{Status: "template"}
	// User-supplied providers were excluded before building the subscription.
	providers, _ := out[proxyProvidersKey].(map[string]any)
	if len(providers) != 2*len(recovery) || providers[sharedProvider] != nil {
		return skip
	}
	plan := checkPlan{
		settings: settings, names: clashProxyNames(out), recovery: recovery,
		proxies: make(map[string]map[string]any), checked: make(map[string]bool),
	}
	groups := proxyGroupList(out[groupsKey])
	if !plan.index(out, groups) {
		return skip
	}
	next := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		group := maps.Clone(g)
		if !plan.convertGroup(group) {
			return skip
		}
		next = append(next, group)
	}
	if !plan.worthSharing() {
		return ClashCheckReport{Status: "savings"}
	}
	payload, hops, ok := plan.payload(out)
	if !ok {
		return skip
	}
	check := map[string]any{
		"enable": true, "url": plan.target.url, "lazy": plan.target.lazy,
		"interval": settings.Interval, "timeout": settings.Timeout,
	}
	if plan.target.status != "" {
		check["expected-status"] = plan.target.status
	}
	if providers == nil {
		providers = make(map[string]any)
	}
	providers[sharedProvider] = map[string]any{
		"type": "inline", "health-check": check, "payload": payload,
	}
	out[proxyProvidersKey] = providers
	out[groupsKey] = append(next, hops...)
	delete(out, "proxies")
	return ClashCheckReport{Status: "shared", Before: plan.count + plan.separate,
		After: len(payload) + plan.separate, Recovery: len(recovery) > 0}
}

func (p *checkPlan) index(out map[string]any, groups []map[string]any) bool {
	for _, proxy := range proxyGroupList(out["proxies"]) {
		name, _ := proxy["name"].(string)
		if name == "" || p.proxies[name] != nil || isKnownClashName(name, nil) || name == "PASS-RULE" {
			return false
		}
		p.proxies[name] = proxy
	}
	for _, g := range groups {
		name, _ := g["name"].(string)
		if name == "" || name == sharedProvider || p.proxies[name] != nil {
			return false
		}
	}
	return !p.directTarget(out["rules"]) && !p.directTarget(out["sub-rules"]) &&
		!p.referencesProxy(out["dns"]) && !p.referencesProxy(out["rule-providers"]) && !p.referencesProxy(out["ntp"])
}

// DNS server fragments and download detours also resolve through the global
// adapter map, outside the group that consumes the inline provider.
func (p *checkPlan) referencesProxy(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for _, child := range v {
			if p.referencesProxy(child) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, p.referencesProxy)
	case string:
		return p.proxies[v] != nil || p.dnsDetour(v)
	}
	return false
}

func (p *checkPlan) dnsDetour(server string) bool {
	_, fragment, ok := strings.Cut(server, "#")
	if !ok {
		return false
	}
	for part := range strings.SplitSeq(fragment, "&") {
		name, err := url.PathUnescape(part)
		if err != nil || p.proxies[name] != nil {
			return true
		}
	}
	return false
}

// An inline member is not a top-level adapter. A rule naming it directly
// would stop working even when the group lists look identical.
func (p *checkPlan) directTarget(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for _, rules := range v {
			if p.directTarget(rules) {
				return true
			}
		}
	case []any:
		for _, rule := range v {
			text, ok := rule.(string)
			fields := strings.Split(text, ",")
			i := clashTargetIndex(fields)
			if !ok || (i >= 0 && p.proxies[strings.TrimSpace(fields[i])] != nil) {
				return true
			}
		}
	}
	return false
}

func (p *checkPlan) worthSharing() bool {
	n := len(p.names)
	// Avoid adding periodic probes for manual-only entries. Require both a
	// smaller startup burst and a lower nominal request rate across the groups.
	return n > 0 && len(p.checked) == n && p.count > n && p.rate*float64(p.settings.Interval) > float64(n)+1e-9
}

func (p *checkPlan) convertGroup(g map[string]any) bool {
	if p.usesRecovery(g["name"]) {
		return true
	}
	if g["use"] != nil || asBool(g["include-all-providers"]) || g[dialerKey] != nil {
		return false
	}
	fallback, _ := g[emptyFallbackKey].(string)
	if p.proxies[fallback] != nil {
		return false
	}
	members := proxyNames(g["proxies"])
	if len(p.recovery) > 0 && slices.ContainsFunc(members, func(name string) bool { return p.recovery[name] }) {
		return p.convertWithRecovery(g, members)
	}
	return p.convertOrdinary(g, members)
}

func (p *checkPlan) convertOrdinary(g map[string]any, members []string) bool {
	first := slices.IndexFunc(members, func(n string) bool { return p.proxies[n] != nil })
	if first < 0 {
		return p.keepEmptyOrManual(g, members)
	}
	if !p.matches(g, members[first:]) {
		return false
	}
	switch g["type"] {
	case "select":
		if g["url"] != nil || g["interval"] != nil {
			return false
		}
	case "fallback", "url-test":
		if first != 0 || !p.schedule(g, members) {
			return false
		}
	default:
		return false
	}
	if first > 0 {
		g["proxies"] = members[:first]
	} else {
		delete(g, "proxies")
	}
	g["use"] = []string{sharedProvider}
	return true
}

// Keep group-only selectors intact. A filtered automatic group with no
// matches must still reject traffic if the shared provider yields nothing.
func (p *checkPlan) keepEmptyOrManual(g map[string]any, members []string) bool {
	switch g["type"] {
	case "select":
		return true
	case "fallback", "url-test":
		if !slices.Equal(members, []string{"REJECT"}) || g[emptyFallbackKey] != "REJECT" ||
			!p.matches(g, nil) || !p.schedule(g, nil) {
			return false
		}
		delete(g, "proxies")
		g["use"] = []string{sharedProvider}
		return true
	}
	return false
}

// Mihomo appends provider matches after explicit members. Multiple filters
// can reorder a provider, so only accept a single order-preserving filter.
func (p *checkPlan) matches(g map[string]any, members []string) bool {
	filter, _ := g["filter"].(string)
	exclude, _ := g["exclude-filter"].(string)
	if strings.Contains(filter, "`") || strings.Contains(exclude, "`") {
		return false
	}
	selected, err := service.MatchClashNames(slices.Clone(p.names), filter)
	if err != nil {
		return false
	}
	selected, err = excludeGroupNames(selected, exclude)
	return err == nil && slices.Equal(members, selected)
}

func (p *checkPlan) schedule(g map[string]any, members []string) bool {
	url, _ := g["url"].(string)
	interval, lazy := 300, true
	var ok bool
	if value, exists := g["interval"]; exists {
		if interval, ok = value.(int); !ok || interval < 1 {
			return false
		}
	}
	if value, exists := g["lazy"]; exists {
		if lazy, ok = value.(bool); !ok {
			return false
		}
	}
	target := checkTarget{url: url, lazy: lazy}
	if status := g["expected-status"]; status != nil {
		target.status = fmt.Sprint(status)
	}
	if url == "" || strings.TrimSpace(url) != url || (p.target.url != "" && target != p.target) {
		return false
	}
	p.target = target
	p.count += len(members)
	p.rate += float64(len(members)) / float64(interval)
	for _, n := range members {
		p.checked[n] = true
	}
	g["interval"], g["timeout"] = p.settings.Interval, p.settings.Timeout
	return true
}

// A dialer-proxy must resolve in Mihomo's global adapter map. Keep each
// registration addressable through its own exact, single-member selector.
func (p *checkPlan) payload(out map[string]any) ([]map[string]any, []map[string]any, bool) {
	used := clashNames(out, true)
	hops := map[string]string{}
	var selectors, payload []map[string]any
	for _, name := range p.names {
		proxy := p.proxies[name]
		if raw, exists := proxy[dialerKey]; exists && !p.usesRecovery(raw) {
			via, _ := raw.(string)
			hop := p.proxies[via]
			if hop["type"] != "wireguard" || !asBool(hop["udp"]) || hop[dialerKey] != nil || strings.Contains(via, "`") {
				return nil, nil, false
			}
			if hops[via] == "" {
				label := uniqueOutboundTag("WARP hop "+strconv.Itoa(len(hops)+1), used)
				used[label] = true
				hops[via] = label
				selectors = append(selectors, map[string]any{"name": label, "type": "select", "hidden": true, "use": []string{sharedProvider},
					"filter": "\\A" + regexp.QuoteMeta(via) + "\\z", emptyFallbackKey: "REJECT"})
			}
			proxy = maps.Clone(proxy)
			proxy[dialerKey] = hops[via]
		}
		payload = append(payload, proxy)
	}
	return payload, selectors, true
}
