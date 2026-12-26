package sub

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"reflect"
	"regexp"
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
	inbound uint
	source  string
	profile uint
	proxy   map[string]any
}

type srBinding struct {
	profile    uint
	restricted bool
}

type srChainPlan struct {
	draft       *ShadowrocketDraft
	conditional map[string]uint
	targets     map[string]uint
	observed    map[string]srBinding
	pending     []srDependent
	tunnels     []warp.Tunnel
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

func readSRChainPlan(draft *ShadowrocketDraft) (srChainPlan, error) {
	var common, conditional []warp.ShadowrocketTarget
	var err error
	db := database.GetDB()
	if draft == nil {
		common, conditional, err = warp.ShadowrocketChainBindings(db)
	} else {
		common, conditional, err = warp.PrepareShadowrocketBindings(db, map[string]string{
			warp.ShadowrocketChainSetting:         draft.Chains,
			warp.ShadowrocketWarpOnlyChainSetting: draft.WarpOnly,
		})
	}
	if err != nil {
		return srChainPlan{}, err
	}
	plan := newSRChainPlan(common)
	plan.draft = draft
	plan.conditional = newSRChainPlan(conditional).targets
	return plan, nil
}

// A node-wide mandatory binding applies to every group. A conditional
// one can never turn an ordinary group's direct entry into an EXIT.
func (plan *srChainPlan) binding(source string, restricted bool) srBinding {
	id := plan.targets[source]
	if restricted && id == 0 {
		id = plan.conditional[source]
	}
	return srBinding{profile: id, restricted: restricted}
}

// Remember explicit absences too. Adding a binding can change a GET.
func (plan *srChainPlan) profileFor(source string, restricted bool) uint {
	if plan.observed == nil {
		plan.observed = make(map[string]srBinding)
	}
	b := plan.binding(source, restricted)
	plan.observed[source] = b
	return b.profile
}

// reserveName may rename a tunnel to avoid collisions. Keep the original export
// for the final check. Clash assignments are not part of this comparison.
func (plan *srChainPlan) captureTunnels(tunnels []warp.Tunnel) {
	for _, t := range tunnels {
		plan.tunnels = append(plan.tunnels, warp.Tunnel{ProfileID: t.ProfileID, Slot: t.Slot, Proxy: maps.Clone(t.Proxy)})
	}
}

// A policy edit or a queued WARP removal need not touch the client row.
// Fail a stale GET before writing YAML. Do not retry with a different policy.
func (plan srChainPlan) current(client *model.Client) bool {
	db := database.GetDB()
	now, err := warp.Subscription(db, *client)
	if err != nil || !slices.EqualFunc(plan.tunnels, now, func(old, next warp.Tunnel) bool {
		return old.ProfileID == next.ProfileID && old.Slot == next.Slot && reflect.DeepEqual(old.Proxy, next.Proxy)
	}) {
		return false
	}
	// A previously direct target may now require a hop, even if this
	// client did not have a WARP profile when the request started.
	if len(plan.observed) == 0 {
		return true
	}
	latest, err := readSRChainPlan(plan.draft)
	if err != nil {
		return false
	}
	for source, before := range plan.observed {
		if latest.binding(source, before.restricted) != before {
			return false
		}
	}
	return true
}

const srChainUDP = "chain.udp"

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
		return srChainUDP
	}
	if network, present := ob["network"]; present && network != "tcp" && network != "" {
		return srChainUDP
	}
	if enc := ob["packet_encoding"]; enc != nil && enc != "" {
		return srChainUDP
	}
	for _, k := range []string{"flow", "encryption"} {
		if value := ob[k]; value != nil && value != "" {
			return "chain." + k
		}
	}
	return ""
}

// Reserve even a withdrawn EXIT's namespace. Otherwise a matching standalone
// label could silently take over its cached selection. Protect both the old
// "via <tunnel> #n" form and the newer suffixes, including numbered variants.
var srExitSuffix = regexp.MustCompile(`(?i)(\[(EXIT|server) [0-9a-f]{12}\]|\bvia .+ #[0-9]+)(-[0-9]+)*$`)

func srProtectExitName(p map[string]any) {
	name := strings.TrimSpace(srString(p, "name"))
	if loc := srExitSuffix.FindStringIndex(name); loc != nil {
		id := sha256.Sum256([]byte(fmt.Sprintf("%q/%q/%q/%v", name, p["type"], p["server"], p["port"])))
		p["name"] = fmt.Sprintf("%s[server %x]", name[:loc[0]], id[:6])
	}
}

// Use the same address expansion as other formats, but do not allocate
// positional tags. A mandatory target never passes through the direct list.
func (l *shadowrocketList) chainInbound(in *model.Inbound, client *model.Client, remark string, profile uint, fields map[string]any) {
	source := srSource(in.Id, in.SourceNodeID)
	if why := srOriginalChainIssue(in, client, fields); why != "" {
		l.reject(source, why)
		return
	}
	var configs map[string]any
	if srUnmarshal(client.Config, &configs) != nil || applyClientOutboundConfig(in, configs, fields) != nil {
		l.reject(source, "invalid")
		return
	}
	stage := func(_ *model.Inbound, ob map[string]any, label string) {
		ob["tag"] = label
		row := srDependent{source: source, inbound: in.Id, profile: profile}
		l.stageChain(row, ob)
	}
	if err := expandOutboundAddresses(in, fields, remark, stage); err != nil {
		l.reject(source, "invalid")
	}
}

func (l *shadowrocketList) stageChain(row srDependent, ob map[string]any) {
	row.proxy = l.project(ob, row.source)
	if row.proxy == nil {
		return
	}
	if why := srChainIssue(ob); why != "" {
		l.reject(row.source, why)
		return
	}
	row.proxy["udp"] = false
	l.chains.pending = append(l.chains.pending, row)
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

// The suffix distinguishes equally labelled targets and registration slots.
// It is a display hint, never a lookup key. No credentials, client identifiers,
// mutable hop tags, or list positions participate.
func (row srDependent) exitName(hop warp.Tunnel) string {
	name := strings.TrimSpace(srString(row.proxy, "name"))
	if name == "" {
		name = "vless"
	}
	// The old suffix could also identify a direct entry in a cached list.
	// Always bind to the effective endpoint, including a default endpoint
	// that is later repeated as an explicit override (or vice versa).
	key := fmt.Sprintf("%s/%d/%d/%d/%q/%v", row.source, row.inbound, row.profile, hop.Slot, row.proxy["server"], row.proxy["port"])
	id := sha256.Sum256([]byte(key))
	return fmt.Sprintf("%s [EXIT %x]", name, id[:6])
}

// Only use the client's published tunnel maps, after reserveName has made the
// names unique across local, node, external and WARP rows. Never resolve a
// dependency by matching a user-supplied proxy name, nor via a Clash chain.
func (l *shadowrocketList) publishChains(tunnels []warp.Tunnel) {
	if len(l.chains.pending) == 0 {
		return
	}
	byProfile := make(map[uint][]warp.Tunnel)
	reasons := make(map[uint]string)
	for _, t := range tunnels {
		if why := srHopIssue(t.Proxy); why != "" {
			reasons[t.ProfileID] = why
			continue
		}
		byProfile[t.ProfileID] = append(byProfile[t.ProfileID], t)
	}
	for _, row := range l.chains.pending {
		hops := byProfile[row.profile]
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
			p["name"] = row.exitName(hop)
			p[srDialerProxy] = srString(hop.Proxy, "name")
			l.appendNamed(p)
		}
	}
}
