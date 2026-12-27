package sub

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"github.com/dlclark/regexp2"
)

const (
	dialerKey        = "dialer-proxy"
	groupsKey        = "proxy-groups"
	includeAllKey    = "include-all"
	emptyFallbackKey = "empty-fallback"
)

// IDs are scoped to their source. Imported proxies have no owner.
type clashOwner struct {
	node, inbound uint
	nodeLabel     string
}
type clashOwners []clashOwner

func (o *clashOwners) capture(in *model.Inbound, _ map[string]any, _ map[string]bool, label string) bool {
	owner := clashOwner{node: in.SourceNodeID}
	if owner.node == 0 {
		owner.inbound = in.Id
	} else {
		owner.nodeLabel = label
	}
	*o = append(*o, owner)
	return true
}

type chainProxy struct {
	owner clashOwner
	proxy map[string]any
}

func (p chainProxy) accepts(t warp.Tunnel) bool {
	node := p.owner.node != 0 && slices.Contains(t.Nodes, p.owner.node)
	local := p.owner.inbound != 0 && slices.Contains(t.Inbounds, p.owner.inbound)
	if (!node && !local) || p.proxy[dialerKey] != nil {
		return false
	}
	switch p.proxy["type"] {
	case "tuic", "hysteria", "hysteria2":
		return asBool(t.Proxy["udp"])
	}
	return true
}

func clashNames(out map[string]any, defaults bool) map[string]bool {
	// Mihomo installs these adapters before parsing user proxies and
	// constructs GLOBAL separately. Literal rules retain the built-in meaning.
	used := map[string]bool{
		"DIRECT": true, "REJECT": true, "REJECT-DROP": true,
		"COMPATIBLE": true, "PASS": true, "PASS-RULE": true, "GLOBAL": true,
		"Proxy": defaults, "Auto": defaults,
	}
	for _, key := range []string{"proxies", groupsKey} {
		for _, p := range proxyGroupList(out[key]) {
			if name, ok := p["name"].(string); ok {
				used[name] = true
			}
		}
	}
	return used
}

func (p chainProxy) chainName(t warp.Tunnel, via string) nodeLabel {
	if p.owner.nodeLabel == "" {
		return nodeLabel{name: fmt.Sprint(p.proxy["name"]) + " via " + via}
	}
	if t.ChainLabel != "" {
		return nodeLabel{name: p.owner.nodeLabel + " via " + t.ChainLabel}
	}
	return nodeLabel{name: p.owner.nodeLabel, via: " via " + via}
}

func addTunnels(out map[string]any, origins []chainProxy, tunnels []warp.Tunnel, labels nodeLabels) []string {
	if len(tunnels) == 0 {
		return nil
	}
	used := clashNames(out, true)
	var manual []string
	proxies, _ := out["proxies"].([]any)
	add := func(name string, proxy map[string]any) string {
		name = uniqueOutboundTag(name, used)
		used[name] = true
		proxy["name"] = name
		proxies = append(proxies, proxy)
		manual = append(manual, name)
		return name
	}
	for _, t := range tunnels {
		via := add(t.Name, maps.Clone(t.Proxy))
		for _, source := range origins {
			if !source.accepts(t) {
				continue
			}
			p := maps.Clone(source.proxy)
			p[dialerKey] = via
			label := source.chainName(t, via)
			name := add(label.full(), p)
			if source.owner.nodeLabel != "" {
				labels[name] = label
			}
		}
	}
	out["proxies"] = proxies
	return manual
}

// Remove direct entries only after chains copy credentials and final names.
func omitWarpOnlyDirect(out map[string]any, tags []string, origins []chainProxy, warpOnly map[uint]bool) []string {
	if len(warpOnly) == 0 {
		return tags
	}
	hidden := map[string]bool{}
	for _, origin := range origins {
		if warpOnly[origin.owner.node] {
			if name, ok := origin.proxy["name"].(string); ok {
				hidden[name] = true
			}
		}
	}
	proxies, _ := out["proxies"].([]any)
	out["proxies"] = slices.DeleteFunc(proxies, func(value any) bool {
		proxy, _ := value.(map[string]any)
		name, _ := proxy["name"].(string)
		return hidden[name]
	})
	return slices.DeleteFunc(tags, func(name string) bool { return hidden[name] })
}

// include-all-proxies is expanded by Mihomo before health checks. Resolve it
// before classifying group references, including custom template proxies.
func expandIncluded(g map[string]any, all []string) error {
	if !includesAllProxies(g) {
		return nil
	}
	names := proxyNames(g["proxies"])
	filter, _ := g["filter"].(string)
	matched, err := includedProxyNames(all, filter)
	if err != nil {
		return err
	}
	if asBool(g[includeAllKey]) {
		g["include-all-providers"] = true
	}
	delete(g, includeAllKey)
	delete(g, "include-all-proxies")
	g["proxies"] = appendProxyNames(names, matched)
	return nil
}

func includesAllProxies(g map[string]any) bool {
	return asBool(g[includeAllKey]) || asBool(g["include-all-proxies"])
}

// Mihomo uses regexp2 for native group filters, including lookarounds.
func includedProxyNames(all []string, filter string) ([]string, error) {
	if filter == "" {
		return all, nil
	}
	var filters []*regexp2.Regexp
	for _, part := range strings.Split(filter, "`") {
		re, err := regexp2.Compile(part, regexp2.None)
		if err != nil {
			return nil, fmt.Errorf("invalid Mihomo group filter: %w", err)
		}
		re.MatchTimeout = 50 * time.Millisecond
		filters = append(filters, re)
	}
	return matchingProxyNames(all, filters)
}

func matchingProxyNames(all []string, filters []*regexp2.Regexp) ([]string, error) {
	var names []string
	for _, name := range all {
		for _, re := range filters {
			matched, err := re.MatchString(name)
			if err != nil {
				return nil, fmt.Errorf("Mihomo group filter failed: %w", err)
			}
			if matched {
				names = append(names, name)
				break
			}
		}
	}
	return names, nil
}

func uniqueGroupName(groups []map[string]any, all []string) string {
	used := map[string]bool{}
	for _, g := range groups {
		if name, ok := g["name"].(string); ok {
			used[name] = true
		}
	}
	for _, name := range all {
		used[name] = true
	}
	return uniqueOutboundTag("Proxy", used)
}
