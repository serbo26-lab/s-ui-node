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
	excludeTypeKey          = "exclude-type"
	fallbackType            = "fallback"
)

// Expand only published WARP slots, after resolving names, filters and rules.
// Keep the original adapter name for selectors, direct targets and dialer-proxy.
func addWarpRecovery(out map[string]any, selected map[string]bool) map[string]bool {
	if len(selected) == 0 {
		return nil
	}
	groups := proxyGroupList(out[groupsKey])
	for _, g := range groups {
		// Mihomo requires an individual proxy for empty-fallback.
		if target, ok := g[emptyFallbackKey].(string); ok {
			delete(selected, target)
		}
	}
	if len(selected) == 0 {
		return nil
	}
	used := clashNames(out, true)
	original, _ := out[proxyProvidersKey].(map[string]any)
	providers := make(map[string]any)
	maps.Copy(providers, original)
	freezeProviderNames(groups, original, used)
	resolveWarpTypeExclusions(groups, selected)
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

// Mihomo filters by the final adapter type. Resolve exclusions locally, while
// the public WARP names still identify WireGuard and user fallbacks are known.
func resolveWarpTypeExclusions(groups []map[string]any, selected map[string]bool) {
	fallbacks := make(map[string]bool)
	for _, g := range groups {
		if name, ok := g["name"].(string); ok && g["type"] == fallbackType {
			fallbacks[name] = true
		}
	}
	isPair := func(name string) bool { return selected[name] }
	for _, g := range groups {
		exclude, _ := g[excludeTypeKey].(string)
		if exclude == "" {
			continue
		}
		members := proxyNames(g["proxies"])
		if !slices.ContainsFunc(members, isPair) {
			continue
		}
		kinds := strings.Split(exclude, "|")
		if slices.ContainsFunc(kinds, func(kind string) bool { return strings.EqualFold(kind, "wireguard") }) {
			// Keep exclude-type for ordinary WireGuard proxies and providers.
			setWarpGroupMembers(g, slices.DeleteFunc(members, isPair))
		} else {
			excludeUserFallbacks(g, members, kinds, fallbacks)
		}
	}
}

// Exclude only the original fallback groups, not the new WARP pairs.
func excludeUserFallbacks(g map[string]any, members, kinds []string, fallbacks map[string]bool) {
	remaining := slices.DeleteFunc(kinds, func(kind string) bool { return strings.EqualFold(kind, fallbackType) })
	if len(remaining) == len(kinds) {
		return
	}
	g["proxies"] = slices.DeleteFunc(members, func(name string) bool { return fallbacks[name] })
	if len(remaining) == 0 {
		delete(g, excludeTypeKey)
	} else {
		g[excludeTypeKey] = strings.Join(remaining, "|")
	}
}

func setWarpGroupMembers(g map[string]any, members []string) {
	if len(members) > 0 {
		g["proxies"] = members
		return
	}
	if len(proxyNames(g["use"])) > 0 {
		delete(g, "proxies")
		return
	}
	// With no provider or members Mihomo would reject the group at parse
	// time. Use the same target it would return after filtering at runtime.
	target, _ := g[emptyFallbackKey].(string)
	if target == "" {
		target = "COMPATIBLE"
	}
	g["proxies"] = []string{target}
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
		"name": proxy["name"], "type": fallbackType, "hidden": true,
		"use": names, "max-failed-times": 2, "timeout": recoveryFailureWindowMs, emptyFallbackKey: "REJECT",
	}
}
