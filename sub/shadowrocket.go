package sub

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/util"
	"github.com/alireza0/s-ui/warp"
	"gopkg.in/yaml.v3"
)

const srUnsupportedPrefix = "unsupported."
const srIssueLimit = 100

// Only the proxies field is part of the subscription. Diagnostics never
// contain credentials, target names, parser errors or user-supplied URLs.
type shadowrocketList struct {
	Proxies          []map[string]any `yaml:"proxies"`
	issues           []string
	names            map[string]bool
	conversionFailed bool
	deferNames       bool
	chains           srChainPlan
	warpOnly         map[uint]bool
	filter           *srFilterRun
	origins          []string
	dynamic          []map[string]any
	inputs           *srInputs
	personal         []service.PersonalWGProxy
	personalAWG      bool
}

// Keep the conversion result independent of preview notices and their display cap.
func (l *shadowrocketList) reject(source, code string) {
	l.conversionFailed = true
	if l.filter.active() {
		l.filter.excluded++
	}
	l.note(source, code)
}

func (l *shadowrocketList) note(source, code string) {
	if len(l.issues) < srIssueLimit {
		l.issues = append(l.issues, source+":"+code)
	}
}

func (l *shadowrocketList) add(proxy map[string]any) {
	if l.deferNames {
		l.Proxies = append(l.Proxies, proxy)
		return
	}
	srProtectExitName(proxy)
	l.appendNamed(proxy)
}

func (l *shadowrocketList) appendNamed(proxy map[string]any) {
	l.reserveName(proxy)
	l.Proxies = append(l.Proxies, proxy)
}

// Reserve a referenceable name before choosing the YAML row order.
func (l *shadowrocketList) reserveName(proxy map[string]any) {
	if l.names == nil {
		l.names = service.ShadowrocketBuiltinTargets()
	}
	name := strings.TrimSpace(srString(proxy, "name"))
	if name == "" {
		name = srString(proxy, "type")
	}
	name = uniqueOutboundTag(name, l.names)
	proxy["name"] = name
	l.names[name] = true
}

func srString(m map[string]any, key string) string { v, _ := m[key].(string); return v }

func srTransportIssue(ob map[string]any) string {
	for _, key := range []string{"realm", "plugin", "plugin_opts", "tls_fragment", "tls_record_fragment"} {
		if ob[key] != nil && ob[key] != "" {
			return srUnsupportedPrefix + key
		}
	}
	if mux, _ := ob["multiplex"].(map[string]any); asBool(mux["enabled"]) {
		return "unsupported.multiplex"
	}
	return srTransportOptions(ob)
}

func srTransportOptions(ob map[string]any) string {
	t, _ := ob["transport"].(map[string]any)
	if (ob["transport"] != nil && t == nil) || (len(t) > 0 && srString(t, "type") == "") {
		return "transport"
	}
	switch srString(t, "type") {
	case "", "tcp", "ws", "httpupgrade", "grpc", "http":
	default:
		return "transport"
	}
	if paths, ok := t["path"].([]any); ok && len(paths) > 1 {
		return "unsupported.path"
	}
	return srHeaderIssue(t)
}

func srHeaderIssue(t map[string]any) string {
	if headers, ok := t["headers"].(map[string]any); ok {
		for _, value := range headers {
			if list, ok := value.([]any); ok && len(list) > 1 {
				return "unsupported.headers"
			}
		}
		if len(headers) > 0 && t["type"] != "ws" && t["type"] != "httpupgrade" {
			return "unsupported.headers"
		}
	}
	return ""
}

func srTLSIssue(ob map[string]any) string {
	tls, _ := ob["tls"].(map[string]any)
	if ob["tls"] != nil && tls == nil {
		return "tls"
	}
	if len(tls) > 0 {
		if _, ok := tls["enabled"].(bool); !ok {
			return "tls"
		}
	}
	if asBool(tls["disable_sni"]) {
		return "unsupported.disable_sni"
	}
	switch ob["type"] {
	case "hysteria2", "hysteria", "tuic", "anytls":
		if !asBool(tls["enabled"]) {
			return "tls"
		}
	}
	return srTLSOptions(tls)
}

func srNormalizeALPN(tls map[string]any) bool {
	switch value := tls["alpn"].(type) {
	case nil:
		return true
	case string:
		// sing-box accepts a single string as well as a list.
		tls["alpn"] = []any{value}
		return value != ""
	case []any:
		for _, entry := range value {
			if protocol, ok := entry.(string); !ok || protocol == "" {
				return false
			}
		}
		return true
	}
	return false
}

func srTLSOptions(tls map[string]any) string {
	if !srNormalizeALPN(tls) {
		return "tls"
	}
	if ech, _ := tls["ech"].(map[string]any); asBool(ech["enabled"]) {
		return "unsupported.ech"
	}
	for _, key := range []string{"fragment", "record_fragment", "min_version", "max_version", "cipher_suites", "certificate_path", "certificate_public_key_sha256", "client_certificate", "client_key", "client_certificate_path", "client_key_path", "certificate", "key", "key_path"} {
		if tls[key] != nil && tls[key] != "" {
			return srUnsupportedPrefix + key
		}
	}
	reality, _ := tls["reality"].(map[string]any)
	if asBool(reality["enabled"]) && (!asBool(tls["enabled"]) || srString(reality, "public_key") == "" || srString(tls, "server_name") == "") {
		return "reality"
	}
	return ""
}

func srPort(v any) bool { n, e := strconv.ParseUint(fmt.Sprint(v), 10, 16); return e == nil && n > 0 }

func srOutboundIssue(ob map[string]any) string {
	if issue := srDependencyIssue(ob); issue != "" {
		return issue
	}
	if issue := srProtocolIssue(ob); issue != "" {
		return issue
	}
	if issue := srTransportIssue(ob); issue != "" {
		return issue
	}
	if issue := srTLSIssue(ob); issue != "" {
		return issue
	}
	if !srValidHost(srString(ob, "server")) || !srPort(ob["server_port"]) || !srValidPorts(ob["server_ports"]) {
		return "address"
	}
	if issue := srCredentials(ob); issue != "" {
		return issue
	}
	if ob["type"] == "hysteria2" {
		return srHysteria2Issue(ob)
	}
	return ""
}

func srHysteria2Issue(ob map[string]any) string {
	for _, key := range []string{"keepalive", "keep_alive", "keep_alive_interval"} {
		if ob[key] != nil {
			return srUnsupportedPrefix + key
		}
	}
	if ob["obfs"] != nil {
		obfs, ok := ob["obfs"].(map[string]any)
		if !ok {
			return "obfs"
		}
		if (obfs["type"] != "gecko" && obfs["type"] != "salamander") || srString(obfs, "password") == "" {
			return "obfs"
		}
	}
	return ""
}

// Normalize JSON types at this boundary. In particular URI port lists and
// bandwidths otherwise have different Go types than local outbound options.
func (l *shadowrocketList) project(row map[string]any, source string) map[string]any {
	raw, err := json.Marshal(row)
	ob := srDecodeObject(raw, false)
	if err != nil || ob == nil {
		l.reject(source, "invalid")
		return nil
	}
	if why := srOutboundIssue(ob); why != "" {
		l.reject(source, why)
		return nil
	}
	ob["tag"] = srString(ob, "tag")
	p := mapProxy(ob, false)
	if p == nil {
		l.reject(source, "protocol")
		return nil
	}
	if cipher := srString(ob, "security"); ob["type"] == "vmess" && cipher != "" {
		p["cipher"] = cipher
	}
	srProxyTLS(p, ob)
	srProxyNetwork(p, ob)
	if interval := srString(ob, "hop_interval"); interval != "" {
		duration, e := time.ParseDuration(interval)
		if e != nil || duration < time.Second || duration%time.Second != 0 {
			l.reject(source, "unsupported.hop_interval")
			return nil
		}
		p["hop-interval"] = int64(duration / time.Second)
	}
	for key, value := range p {
		if value == nil {
			delete(p, key)
		}
	}
	return p
}

func (l *shadowrocketList) outbound(row map[string]any, source string) {
	if p := l.project(row, source); p != nil {
		l.direct(p, source)
	}
}

func srProxyTLS(p, ob map[string]any) {
	if tls, ok := ob["tls"].(map[string]any); ok {
		if asBool(tls["enabled"]) {
			if alpn, ok := tls["alpn"].([]any); ok {
				p["alpn"] = alpn
			}
			if insecure, ok := tls["insecure"].(bool); ok {
				p["skip-cert-verify"] = insecure
			}
		} else {
			delete(p, "tls")
			delete(p, "skip-cert-verify")
		}
	}
}

func srProxyNetwork(p, ob map[string]any) {
	if udp, ok := ob["udp"].(bool); ok {
		p["udp"] = udp
	} else if ob["network"] == "tcp" {
		p["udp"] = false
	} else if ob["type"] == "hysteria2" || ob["type"] == "tuic" {
		p["udp"] = true
	}
	if value, ok := ob["fastopen"].(bool); ok {
		p["fast-open"] = value
	}
}

func (l *shadowrocketList) inbound(in *model.Inbound, client *model.Client, remark string) {
	source := srSource(in.Id, in.SourceNodeID)
	restricted := l.warpOnly[in.SourceNodeID]
	profile := l.chains.profileFor(source, restricted)
	if restricted || profile != 0 {
		l.markTarget(in, client, remark)
	}
	if restricted && profile == 0 {
		// Still a valid (possibly empty) list, as in link subscriptions.
		l.exclude(source, "warp_only.unbound")
		return
	}
	// Address expansion merges client settings first. Check the
	// original dependency here and the effective one in srOutboundIssue.
	fields := srDecodeObject(in.OutJson, true)
	if fields == nil {
		l.reject(source, "invalid")
		return
	}
	if why := srDependencyIssue(fields); why != "" {
		l.reject(source, why)
		return
	}
	if profile != 0 {
		l.chainInbound(in, client, remark, profile, fields)
		return
	}
	// One damaged inbound must not remove other assignments.
	out, _, err := (&JsonService{}).decodeOutbounds(srUnmarshal, client.Config, []*model.Inbound{in}, remark, nil)
	if err != nil || out == nil || len(*out) == 0 {
		l.reject(source, "invalid")
		return
	}
	for _, ob := range *out {
		if p := l.project(ob, source); p != nil {
			l.direct(p, srEntrySource(source, in.Id))
		}
	}
}

func (l *shadowrocketList) externalURI(raw, source string) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		l.reject(source, "invalid")
		return
	}
	if u.Scheme == "wireguard" {
		l.externalWireGuard(u, source)
		return
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		l.reject(source, "invalid")
		return
	}
	if why := srQueryIssue(q); why != "" {
		l.reject(source, why)
		return
	}
	if u.Scheme == "vmess" {
		normalized, why := srVMessLink(u.Host + u.Path)
		if why != "" {
			l.reject(source, why)
			return
		}
		raw = normalized
	}
	ob, _, err := util.GetOutboundForClash(raw, 0)
	if err != nil || ob == nil {
		l.reject(source, "protocol")
		return
	}
	if why := srLinkOptions(*ob, q); why != "" {
		l.reject(source, why)
		return
	}
	l.outbound(*ob, source)
}

func (l *shadowrocketList) externalLinks(client *model.Client, fetch bool) {
	var rows []json.RawMessage
	if len(client.Links) > 0 && json.Unmarshal(client.Links, &rows) != nil {
		l.reject("external", "invalid")
		return
	}
	for i, row := range rows {
		source := fmt.Sprintf("external.%d", i+1)
		var link Link
		if json.Unmarshal(row, &link) != nil {
			l.reject(source, "invalid")
			continue
		}
		if l.filter.active() && (link.Type == "external" || link.Type == "sub") {
			l.filteredExternal(client, link, source, i+1, fetch)
			continue
		}
		l.addUnfilteredLink(link, source, fetch)
	}
}

func (l *shadowrocketList) addUnfilteredLink(link Link, source string, fetch bool) {
	switch link.Type {
	case "local":
		// Regenerated from current assignments below.
		return
	case "external":
		l.externalURI(link.Uri, source)
	case "sub":
		if !fetch {
			l.note(source, "deferred")
			return
		}
		// Only the existing client's explicit subscription sources. Never follow
		// any of the addresses in a rules document or a returned proxy.
		l.remoteContent(util.GetExternalLink(link.Uri), source)
	default:
		l.reject(source, "invalid")
	}
	// With limits off we still need the origin kind for label allocation.
	// Leave the provider URL and its parameters out of this list.
	for len(l.origins) < len(l.Proxies) {
		l.origins = append(l.origins, link.Type)
	}
}

func (l *shadowrocketList) remoteContent(data, source string) {
	data = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(data), "\ufeff"))
	switch {
	case data == "":
		l.reject(source, "unavailable")
	case strings.HasPrefix(data, "<"):
		// An HTML error page can itself contain example proxy links.
		l.reject(source, "invalid")
	case strings.HasPrefix(data, "{"):
		l.remoteJSON(data, source)
	default:
		base := len(l.Proxies)
		for line := range strings.SplitSeq(data, "\n") {
			if len(l.Proxies)-base >= util.MaxExternalOutbounds {
				break
			}
			if value := strings.TrimSpace(line); value != "" {
				l.externalURI(value, source)
			}
		}
	}
}

func (l *shadowrocketList) remoteJSON(data, source string) {
	var parsed struct {
		Outbounds []json.RawMessage `json:"outbounds"`
	}
	if json.Unmarshal([]byte(data), &parsed) != nil || len(parsed.Outbounds) == 0 {
		l.reject(source, "invalid")
		return
	}
	base := len(l.Proxies)
	for _, raw := range parsed.Outbounds {
		if len(l.Proxies)-base >= util.MaxExternalOutbounds {
			break
		}
		ob := srExternalObject(raw)
		if ob == nil {
			l.reject(source, "invalid")
			continue
		}
		if ob["type"] == "vmess" {
			if why := srVMessNumbers(ob, "alter_id", "server_port"); why != "" {
				l.reject(source, why)
				continue
			}
		}
		l.outbound(ob, source)
	}
}

// Do not retain local or confirmed node assignments across a potentially
// slow provider request. Assign names in publication order after the wait.
func shadowrocketServers(client *model.Client, fetch bool) (*shadowrocketList, error) {
	f, err := newSRFilterRun("", "", nil)
	if err != nil {
		return nil, err
	}
	return renderSRServers(client, f, fetch)
}

func renderSRServers(client *model.Client, f *srFilterRun, fetch bool) (*shadowrocketList, error) {
	external := &shadowrocketList{deferNames: true, filter: f}
	external.externalLinks(client, fetch)
	return assembleShadowrocketServers(client, external)
}

func (l *shadowrocketList) addExternal(external *shadowrocketList) {
	l.origins = append(l.origins, external.origins...)
	for i, p := range external.Proxies {
		// Active filters defer provider names in filterDirect. Use the same
		// priority on an unfiltered GET when personal selectors exist.
		if !l.filter.active() && len(l.personal) > 0 && i < len(external.origins) && external.origins[i] == "sub" {
			srProtectExitName(p)
			l.dynamic = append(l.dynamic, p)
			l.Proxies = append(l.Proxies, p)
			continue
		}
		l.add(p)
	}
	l.conversionFailed = l.conversionFailed || external.conversionFailed
	l.issues = append(l.issues, external.issues[:min(len(external.issues), srIssueLimit-len(l.issues))]...)
}

type srInputs struct {
	local   []*model.Inbound
	remote  *nodes.ConfirmedSubscription
	invalid bool
}

func readSRInputs(client *model.Client) (*srInputs, error) {
	inputs := &srInputs{}
	db := database.GetDB()
	var ids []uint
	if len(client.Inbounds) > 0 && json.Unmarshal(client.Inbounds, &ids) != nil {
		inputs.invalid = true
		ids = nil
	}
	if len(ids) > 0 {
		var locals []*model.Inbound
		if err := db.Preload("Tls").Where("id IN ? AND enable = ?", ids, true).Order("id").Find(&locals).Error; err != nil {
			return nil, err
		}
		byID := map[uint]*model.Inbound{}
		for _, in := range locals {
			byID[in.Id] = in
		}
		for _, id := range ids {
			if in := byID[id]; in != nil {
				inputs.local = append(inputs.local, in)
				delete(byID, id)
			}
		}
	}
	var err error
	inputs.remote, err = nodes.NewConfirmedSubscription(db, *client)
	return inputs, err
}

func (l *shadowrocketList) inputsCurrent(client *model.Client) bool {
	if !l.filter.active() {
		return true
	}
	now, err := readSRInputs(client)
	return err == nil && reflect.DeepEqual(now.local, l.inputs.local) && reflect.DeepEqual(now.remote.Inbounds, l.inputs.remote.Inbounds)
}

func assembleShadowrocketServers(client *model.Client, external *shadowrocketList) (*shadowrocketList, error) {
	db := database.GetDB()
	var draft *ShadowrocketDraft
	if external.filter != nil {
		draft = external.filter.draft
	}
	plan, err := readSRChainPlan(draft)
	if err != nil {
		return nil, err
	}
	inputs, err := readSRInputs(client)
	if err != nil {
		return nil, err
	}
	l := &shadowrocketList{chains: plan, filter: external.filter, inputs: inputs, deferNames: external.filter.active()}
	if inputs.invalid {
		l.reject("local", "invalid")
	}
	remark := nodeRemark(&service.SettingService{}, client)
	for _, in := range inputs.local {
		l.inbound(in, client, remark)
	}
	l.warpOnly = make(map[uint]bool)
	for _, in := range inputs.remote.Inbounds {
		l.warpOnly[in.SourceNodeID] = inputs.remote.WarpOnly[in.SourceNodeID]
		l.inbound(in, client, remark)
	}
	l.personal, err = service.PersonalWGForClient(db, client)
	if err != nil {
		return nil, err
	}
	l.addExternal(external)
	l.filterDirect()
	tunnels, err := warp.Subscription(db, *client)
	if err != nil {
		return nil, err
	}
	l.chains.captureTunnels(tunnels)
	for _, t := range tunnels {
		// These are already client-scoped, published tunnel maps. Clash chain
		// assignments never opt an operator into a different routing mechanism.
		srProtectExitName(t.Proxy)
		l.reserveName(t.Proxy)
	}
	tunnels, eligible := l.filterTunnels(tunnels)
	for _, t := range tunnels {
		if len(t.Nodes)+len(t.Inbounds) > 0 {
			l.note("warp", "chain")
		}
	}
	// Leave unrelated entries in place. Every generated EXIT points
	// forward to an already named, client-scoped tunnel.
	l.publishChains(eligible)
	l.publishPersonal(client)
	// Only list GET sees remote feeds. Allocate their names last so a
	// remote entry cannot displace a stable selector or HOP reference.
	for _, p := range l.dynamic {
		l.reserveName(p)
	}
	for _, t := range tunnels {
		l.Proxies = append(l.Proxies, t.Proxy)
	}
	return l, nil
}

func (l *shadowrocketList) yaml() ([]byte, error) {
	// Shadowrocket imports the WG interval as "keepalive". Translate only
	// at the output boundary to keep shared profiles and filter signatures stable.
	proxies := l.Proxies
	copied := false
	for i, p := range proxies {
		interval, ok := p["persistent-keepalive"]
		if !ok || p["type"] != "wireguard" {
			continue
		}
		if !copied {
			proxies = slices.Clone(proxies)
			copied = true
		}
		wire := maps.Clone(p)
		delete(wire, "persistent-keepalive")
		wire["keepalive"] = interval
		proxies[i] = wire
	}
	return yaml.Marshal(&shadowrocketList{Proxies: proxies})
}
