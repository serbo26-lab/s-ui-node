package sub

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/warp"
)

const (
	// Provider timeout limits one health probe. The group timeout is the
	// window for two dial failures to trigger a check of both providers.
	recoveryProbeTimeoutMs  = 2400
	recoveryFailureWindowMs = 15500
	allProvidersKey         = "include-all-providers"
)

// Expand only published WARP slots, after resolving names, filters and rules.
// Keep the original adapter name for selectors, direct targets and dialer-proxy.
func addWarpRecovery(out map[string]any, selected map[string]bool) map[string]bool {
	if len(selected) == 0 {
		return nil
	}
	groups := proxyGroupList(out[groupsKey])
	for _, g := range groups {
		protectWarpReferences(g, selected)
	}
	if len(selected) == 0 {
		return nil
	}
	used := clashNames(out, true)
	original, _ := out[proxyProvidersKey].(map[string]any)
	providers := make(map[string]any)
	maps.Copy(providers, original)
	freezeProviderNames(groups, original, used)
	var kept []any
	var pairs []map[string]any
	proxies, _ := out["proxies"].([]any)
	for _, raw := range proxies {
		proxy, _ := raw.(map[string]any)
		name, _ := proxy["name"].(string)
		if !selected[name] || proxy["type"] != "wireguard" {
			kept = append(kept, raw)
			continue
		}
		pairs = append(pairs, warpRecoveryPair(proxy, providers, used, len(pairs)+1))
	}
	out[proxyProvidersKey] = providers
	out[groupsKey] = append(groups, pairs...)
	out["proxies"] = kept
	return selected
}

func freezeProviderNames(groups []map[string]any, original map[string]any, used map[string]bool) {
	names := slices.Sorted(maps.Keys(original))
	for _, name := range names {
		used[name] = true
	}
	// Mihomo replaces use with the sorted provider list for include-all.
	// Freeze that list before adding private providers to avoid extra members.
	for _, g := range groups {
		for _, name := range proxyNames(g["use"]) {
			used[name] = true
		}
		if asBool(g[allProvidersKey]) {
			delete(g, allProvidersKey)
			if len(names) > 0 {
				g["use"] = names
			} else {
				delete(g, "use")
			}
		}
	}
}

func protectWarpReferences(g map[string]any, selected map[string]bool) {
	// Mihomo requires an individual proxy for empty-fallback.
	if target, ok := g[emptyFallbackKey].(string); ok {
		delete(selected, target)
	}
	exclude, _ := g["exclude-type"].(string)
	for _, kind := range strings.Split(exclude, "|") {
		if strings.EqualFold(kind, "wireguard") || strings.EqualFold(kind, "fallback") {
			for _, member := range proxyNames(g["proxies"]) {
				delete(selected, member)
			}
			return
		}
	}
}

func warpRecoveryPair(proxy, providers map[string]any, used map[string]bool, number int) map[string]any {
	var names []string
	for i, role := range []string{"primary", "reserve"} {
		name := uniqueOutboundTag("WARP "+role+" "+strconv.Itoa(number), used)
		used[name] = true
		names = append(names, name)
		adapter := maps.Clone(proxy)
		adapter["name"] = name
		interval := 0
		if i == 0 {
			interval = 3
		}
		providers[name] = map[string]any{
			"type": "inline", "payload": []any{adapter},
			"health-check": map[string]any{
				"enable": i == 0, "interval": interval, "lazy": true,
				"url": warp.RecoveryCheckURL(), "timeout": recoveryProbeTimeoutMs,
			},
		}
	}
	// Specifying a URL here would register additional tests on both providers.
	return map[string]any{
		"name": proxy["name"], "type": "fallback", "hidden": true,
		"use": names, "max-failed-times": 2, "timeout": recoveryFailureWindowMs, emptyFallbackKey: "REJECT",
	}
}
