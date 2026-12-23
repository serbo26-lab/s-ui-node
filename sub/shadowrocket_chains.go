package sub

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
)

// Target identities, unlike tags, cannot collide between a node and a
// local inbound. A node assignment applies to all of its published addresses.
func srSource(inbound, node uint) string {
	if node != 0 {
		return fmt.Sprintf("node.%d", node)
	}
	return fmt.Sprintf("local.%d", inbound)
}

type srDependent struct {
	source  string
	profile uint
	proxy   map[string]any
}

type srChainPlan struct {
	targets  map[string]uint
	observed map[string]uint
	pending  []srDependent
	tunnels  []warp.Tunnel
}

func newSRChainPlan(targets []warp.ShadowrocketTarget) srChainPlan {
	if len(targets) == 0 {
		return srChainPlan{}
	}
	plan := srChainPlan{targets: make(map[string]uint, len(targets))}
	// warp.ShadowrocketChains rejects duplicate targets and zero profile IDs.
	for _, t := range targets {
		plan.targets[srSource(t.InboundID, t.NodeID)] = t.ProfileID
	}
	return plan
}

// Only bindings relevant to this subscription can invalidate its response.
// Also remember an explicit absence (zero) in case a hop becomes mandatory.
func (plan *srChainPlan) profileFor(source string) uint {
	if plan.observed == nil {
		plan.observed = make(map[string]uint)
	}
	id := plan.targets[source]
	plan.observed[source] = id
	return id
}

// add may rename a tunnel to avoid collisions. Keep the original export
// for the final check. Clash assignments are not part of this comparison.
func (plan *srChainPlan) captureTunnels(tunnels []warp.Tunnel) {
	for _, t := range tunnels {
		plan.tunnels = append(plan.tunnels, warp.Tunnel{ProfileID: t.ProfileID, Proxy: maps.Clone(t.Proxy)})
	}
}

// A policy edit or a queued WARP removal need not touch the client row.
// Fail a stale GET before writing YAML. Do not retry with a different policy.
func (plan srChainPlan) current(client *model.Client) bool {
	db := database.GetDB()
	if len(plan.tunnels) != 0 {
		now, err := warp.Subscription(db, *client)
		if err != nil || !slices.EqualFunc(plan.tunnels, now, func(old, next warp.Tunnel) bool {
			return old.ProfileID == next.ProfileID && reflect.DeepEqual(old.Proxy, next.Proxy)
		}) {
			return false
		}
	}
	// A previously direct target may now require a hop, even if this
	// client did not have a WARP profile when the request started.
	if len(plan.observed) == 0 {
		return true
	}
	rows, err := warp.ShadowrocketChains(db)
	if err != nil {
		return false
	}
	latest := newSRChainPlan(rows)
	for source, profile := range plan.observed {
		if latest.targets[source] != profile {
			return false
		}
	}
	return true
}

// This projection is limited to the tested TCP over plain WebSocket path.
// Reject explicit alternate transport choices rather than erasing them.
func srChainIssue(ob map[string]any) string {
	if ob["type"] != "vless" {
		return "chain.protocol"
	}
	transport, _ := ob["transport"].(map[string]any)
	if transport["type"] != "ws" {
		return "chain.transport"
	}
	if !srChainWebSocket(transport) {
		return "chain.transport"
	}
	if tls, _ := ob["tls"].(map[string]any); tls["enabled"] == true {
		return "chain.tls"
	}
	if udp, present := ob["udp"]; present && udp != false {
		return "chain.udp"
	}
	if network, present := ob["network"]; present && network != "tcp" && network != "" {
		return "chain.udp"
	}
	if enc := ob["packet_encoding"]; enc != nil && enc != "" {
		return "chain.udp"
	}
	for _, k := range []string{"flow", "encryption"} {
		if value := ob[k]; value != nil && value != "" {
			return "chain." + k
		}
	}
	return ""
}

// Do not enqueue a direct proxy at any point for a required dependency.
// project performs the normal validation, including post-merge dependencies.
func (l *shadowrocketList) stageChain(source string, profile uint, ob map[string]any) {
	p := l.project(ob, source)
	if p == nil {
		return
	}
	if why := srChainIssue(ob); why != "" {
		l.reject(source, why)
		return
	}
	p["udp"] = false
	l.chains.pending = append(l.chains.pending, srDependent{source, profile, p})
}

func srHopIssue(p map[string]any) string {
	if p["type"] != "wireguard" || srDependencyIssue(p) != "" {
		return "chain.hop"
	}
	if p["udp"] != true {
		return "chain.hop_udp"
	}
	if options, _ := p["amnezia-wg-option"].(map[string]any); len(options) == 0 {
		return "chain.awg"
	}
	return ""
}

// Only use the client's published tunnel maps, after add has made the
// names unique across local, node, external and WARP rows. Never resolve a
// dependency by matching a user-supplied proxy name, nor via a Clash chain.
func (l *shadowrocketList) publishChains(tunnels []warp.Tunnel) {
	if len(l.chains.pending) == 0 {
		return
	}
	names := make(map[uint][]string)
	reasons := make(map[uint]string)
	for _, t := range tunnels {
		if why := srHopIssue(t.Proxy); why != "" {
			reasons[t.ProfileID] = why
			continue
		}
		names[t.ProfileID] = append(names[t.ProfileID], srString(t.Proxy, "name"))
	}
	for _, row := range l.chains.pending {
		hops := names[row.profile]
		if len(hops) == 0 {
			why := reasons[row.profile]
			if why == "" {
				why = "chain.unavailable"
			}
			l.reject(row.source, why)
			continue
		}
		for _, hop := range hops {
			p := maps.Clone(row.proxy)
			name := strings.TrimSpace(srString(p, "name"))
			if name == "" {
				name = "vless"
			}
			p["name"] = name + " via " + hop
			p[srDialerProxy] = hop
			l.add(p)
		}
	}
}
