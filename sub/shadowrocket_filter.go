package sub

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"reflect"
	"slices"
	"strings"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/util"
	"github.com/alireza0/s-ui/warp"
	"golang.org/x/net/idna"
)

// The editor only sees server-issued descriptors. Never send a proxy map,
// subscription URL, client config, parser error or raw credential.
type ShadowrocketFilterInfo struct {
	Count      int           `json:"count"`
	Excluded   int           `json:"excluded"`
	Deferred   int           `json:"deferred"`
	Issues     []string      `json:"issues"`
	Candidates []srCandidate `json:"candidates"`
	Sources    []srProvider  `json:"sources"`
	Problem    string        `json:"problem,omitempty"`
}
type srCandidate struct {
	PersonalID uint                       `json:"personalId,omitempty"`
	Rule       service.ShadowrocketPermit `json:"rule"`
	Allowed    bool                       `json:"allowed"`
	Reason     string                     `json:"reason,omitempty"`
	SNI        string                     `json:"sni,omitempty"`
}
type srProvider struct {
	Source string `json:"source"`
	Index  int    `json:"index"`
}

// One run per request. A draft can only affect the administrator's preview.
type srFilterRun struct {
	draft      *ShadowrocketDraft
	approved   map[service.ShadowrocketPermit]bool
	stale      bool
	saved      service.ShadowrocketFilter
	enabled    bool
	key        []byte
	allow      map[service.ShadowrocketPermit]bool
	sources    map[string]bool
	restricted map[string]bool
	preview    *ShadowrocketFilterInfo
	inspect    string
	deferred   int
	excluded   int
	seen       map[service.ShadowrocketPermit]bool
}

func newSRFilterRun(draft, inspect string, preview *ShadowrocketFilterInfo) (*srFilterRun, error) {
	saved, err := service.ReadShadowrocketFilter(database.GetDB())
	if err != nil {
		return nil, err
	}
	f := &srFilterRun{saved: saved, preview: preview, inspect: inspect}
	policy := saved
	if preview != nil && draft != "" {
		policy, err = service.ParseShadowrocketFilter(draft)
		if err != nil {
			return nil, err
		}
	}
	f.enabled = policy.Enabled
	if !f.active() {
		return f, nil
	}
	f.key, err = (&service.SettingService{}).ShadowrocketFilterKey()
	if err != nil {
		return nil, err
	}
	f.allow = make(map[service.ShadowrocketPermit]bool, len(policy.Allow))
	f.sources = make(map[string]bool)
	f.approved = make(map[service.ShadowrocketPermit]bool, len(policy.Allow))
	f.restricted = make(map[string]bool)
	f.seen = make(map[service.ShadowrocketPermit]bool)
	for _, rule := range policy.Allow {
		f.allow[rule] = true
		f.sources[rule.Source] = true
		rule.Signature = ""
		f.approved[rule] = true
	}
	return f, nil
}

func (f *srFilterRun) active() bool { return f != nil && (f.enabled || f.preview != nil) }

func (f *srFilterRun) current() bool {
	now, err := service.ReadShadowrocketFilter(database.GetDB())
	if err != nil || !reflect.DeepEqual(now, f.saved) {
		return false
	}
	if !f.active() {
		return true
	}
	key, err := (&service.SettingService{}).ShadowrocketFilterKey()
	return err == nil && hmac.Equal(key, f.key)
}

// Use distinct domains for sources and rows. JSON keeps the tuple unambiguous,
// including IPv6 literals and arbitrary user-supplied link components.
func (f *srFilterRun) digest(kind string, values ...any) string {
	mac := hmac.New(sha256.New, f.key)
	mac.Write([]byte(kind))
	if json.NewEncoder(mac).Encode(values) != nil {
		return ""
	}
	return hex.EncodeToString(mac.Sum(nil))
}

// The filter is global: identical assigned URLs share one approval. The
// renderer still derives candidates exclusively from each client's own links.
func (f *srFilterRun) externalSource(link Link) string {
	return link.Type + "." + f.digest("source", link.Type, link.Uri)
}

func srEntrySource(source string, inbound uint) string {
	if strings.HasPrefix(source, "node.") {
		return fmt.Sprintf("%s.%d", source, inbound)
	}
	return source
}

func srEndpoint(host string, port any) string {
	host = strings.ToLower(strings.TrimSuffix(util.NormalizeHost(host), "."))
	if strings.IndexFunc(host, func(r rune) bool { return r > 127 }) >= 0 {
		if ascii, err := idna.Lookup.ToASCII(host); err == nil {
			host = ascii
		}
	}
	return net.JoinHostPort(host, fmt.Sprint(port))
}

func srMode(p map[string]any) (network, tls string) {
	network = srString(p, "network")
	if network == "" {
		network = "tcp"
	}
	switch p["type"] {
	case "wireguard":
		network = "udp"
	case "hysteria", "hysteria2", "tuic":
		network = "quic"
	}
	if opts, _ := p["ws-opts"].(map[string]any); opts["v2ray-http-upgrade"] == true {
		network = "httpupgrade"
	}
	switch {
	case p["reality-opts"] != nil:
		tls = "reality"
	case p["skip-cert-verify"] == true:
		tls = "insecure"
	case p["tls"] == true:
		tls = "tls"
	default:
		tls = "none"
	}
	return
}

// Pin the complete effective representation, including WS options, SNI,
// certificate policy, port ranges and UDP flags. Managed credentials and
// published WARP slots are supplied by the existing per-client access checks.
func (f *srFilterRun) rule(source, role string, profile uint, p map[string]any) service.ShadowrocketPermit {
	network, tls := srMode(p)
	r := service.ShadowrocketPermit{Source: source, Protocol: srString(p, "type"), Transport: network, TLS: tls, Role: role, Profile: profile, Endpoint: srEndpoint(srString(p, "server"), p["port"])}
	params := maps.Clone(p)
	// Renaming a personal row can change the target of an existing rule.
	// Keep every effective parameter, including all keys, under the MAC.
	if !strings.HasPrefix(source, srPersonalPrefix) {
		delete(params, "name")
	}
	delete(params, srDialerProxy)
	switch {
	case strings.HasPrefix(source, "warp."):
		for _, key := range []string{"private-key", "public-key", "ip", "ipv6", "reserved"} {
			delete(params, key)
		}
	case strings.HasPrefix(source, "node."), strings.HasPrefix(source, "local."):
		for _, key := range []string{"uuid", "password", "username", "psk", "auth-str"} {
			delete(params, key)
		}
	}
	r.Signature = f.digest("variant", r, params)
	return r
}

func (f *srFilterRun) permits(r service.ShadowrocketPermit) bool {
	if !f.enabled || (r.Signature != "" && f.allow[r]) {
		return true
	}
	// A changed signature (including after a secret reset) is never a
	// match. Use the visible fields only to explain why approval is needed.
	r.Signature = ""
	if f.approved[r] || (strings.HasPrefix(r.Source, srPersonalPrefix) && f.sources[r.Source]) {
		f.stale = true
	}
	return false
}

func (f *srFilterRun) record(r service.ShadowrocketPermit, p map[string]any, reason string, personalID uint) {
	if f.preview == nil || f.seen[r] {
		return
	}
	f.seen[r] = true
	if !r.Valid() {
		if len(f.preview.Issues) < srIssueLimit {
			f.preview.Issues = append(f.preview.Issues, r.Source+":invalid")
		}
		return
	}
	sni := srString(p, "servername")
	if sni == "" {
		sni = srString(p, "sni")
	}
	if !srValidHost(sni) {
		sni = ""
	}
	f.preview.Candidates = append(f.preview.Candidates, srCandidate{PersonalID: personalID, Rule: r, Allowed: reason == "", Reason: reason, SNI: sni})
}

func (l *shadowrocketList) exclude(source, reason string) {
	if l.filter != nil {
		l.filter.excluded++
	}
	l.note(source, reason)
}

// Block direct copies of a mandatory endpoint even under an unrelated label.
// The normal conversion path still validates the original and expanded EXIT.
func (l *shadowrocketList) markTarget(in *model.Inbound, c *model.Client, remark string) {
	if !l.filter.active() {
		return
	}
	out, _, err := (&JsonService{}).decodeOutbounds(srUnmarshal, c.Config, []*model.Inbound{in}, remark, nil)
	if err != nil || out == nil {
		return
	}
	for _, o := range *out {
		l.filter.restricted[srEndpoint(srString(o, "server"), o["server_port"])] = true
	}
}

func (l *shadowrocketList) direct(p map[string]any, source string) {
	if l.filter.active() {
		l.origins = append(l.origins, source)
	}
	l.add(p)
}

const srFilterDenied = "filter.denied"

func (l *shadowrocketList) filterDirect() {
	f := l.filter
	if !f.active() {
		return
	}
	proxies := l.Proxies
	l.Proxies = nil
	l.deferNames = false
	for i, p := range proxies {
		source := l.origins[i]
		r := f.rule(source, "direct", 0, p)
		reason := ""
		if !f.permits(r) || (f.enabled && f.restricted[r.Endpoint]) {
			reason = srFilterDenied
		}
		f.record(r, p, reason, 0)
		dynamic := (f.enabled || len(l.personal) > 0) && strings.HasPrefix(source, "sub.")
		// Keep the original static label even if a duplicate preceding it
		// is filtered out. A dropped row must not retarget a named rule.
		srProtectExitName(p)
		if !dynamic {
			l.reserveName(p)
		}
		if reason != "" {
			l.exclude(source, reason)
			continue
		}
		if dynamic {
			l.dynamic = append(l.dynamic, p)
		}
		l.Proxies = append(l.Proxies, p)
	}
}

type srRelayChoice struct {
	standalone, hop service.ShadowrocketPermit
	compatible      bool
}

// A standalone permission never enables a dialer. A hop permission only
// publishes a visible registration when an authorized EXIT actually uses it.
func (l *shadowrocketList) filterTunnels(all []warp.Tunnel) (visible, eligible []warp.Tunnel) {
	f := l.filter
	if !f.active() {
		return all, all
	}
	choices, available := f.relayChoices(all)
	used := l.filterExits(available)
	for i, t := range all {
		standalone, via := f.recordRelay(t, choices[i], used[t.ProfileID])
		if standalone || via {
			visible = append(visible, t)
		} else {
			l.exclude("warp", srFilterDenied)
		}
		if via || !f.enabled {
			eligible = append(eligible, t)
		}
	}
	return
}

func (f *srFilterRun) relayChoices(all []warp.Tunnel) ([]srRelayChoice, map[uint]bool) {
	choices := make([]srRelayChoice, len(all))
	available := make(map[uint]bool)
	for i, t := range all {
		source := fmt.Sprintf("warp.%d", t.ProfileID)
		choices[i].standalone = f.rule(source, "standalone", 0, t.Proxy)
		if srHopIssue(t.Proxy) == "" {
			choices[i].compatible = true
			choices[i].hop = f.rule(source, "hop", 0, t.Proxy)
			if f.permits(choices[i].hop) {
				available[t.ProfileID] = true
			}
		}
	}
	return choices, available
}

func (f *srFilterRun) recordRelay(t warp.Tunnel, c srRelayChoice, used bool) (standalone, via bool) {
	standalone = f.permits(c.standalone)
	via = c.compatible && f.permits(c.hop) && used
	f.record(c.standalone, t.Proxy, srDecision(standalone), 0)
	if c.compatible {
		reason := srDecision(f.permits(c.hop))
		if reason == "" && !via {
			reason = "filter.unused"
		}
		f.record(c.hop, t.Proxy, reason, 0)
	}
	return
}

func srDecision(ok bool) string {
	if !ok {
		return srFilterDenied
	}
	return ""
}

func (l *shadowrocketList) filterExits(available map[uint]bool) map[uint]bool {
	f := l.filter
	used := map[uint]bool{}
	l.chains.pending = slices.DeleteFunc(l.chains.pending, func(row srDependent) bool {
		r := f.rule(srEntrySource(row.source, row.inbound), "exit", row.profile, row.proxy)
		reason := srDecision(f.permits(r))
		if reason == "" && !available[row.profile] {
			reason = "filter.hop"
		}
		f.record(r, row.proxy, reason, 0)
		if reason != "" && f.enabled {
			l.exclude(row.source, reason)
			return true
		}
		used[row.profile] = true
		return false
	})
	return used
}

type ShadowrocketDraft struct {
	Template, Chains, WarpOnly string
}

func previewTemplate(draft *ShadowrocketDraft) (string, error) {
	if draft != nil {
		return draft.Template, nil
	}
	cfg, err := (&service.SettingService{}).ShadowrocketSettings()
	return cfg.Template, err
}

func ShadowrocketFilterPreview(id uint, policy, inspect string) ShadowrocketFilterInfo {
	return PreviewShadowrocketDraft(id, policy, inspect, nil)
}

func PreviewShadowrocketDraft(id uint, policy, inspect string, draft *ShadowrocketDraft) ShadowrocketFilterInfo {
	c, err := subscriptionClient(id)
	if err != nil {
		return ShadowrocketFilterInfo{Problem: "access"}
	}
	result := ShadowrocketFilterInfo{Candidates: []srCandidate{}, Sources: []srProvider{}}
	f, err := newSRFilterRun(policy, inspect, &result)
	if err != nil {
		return ShadowrocketFilterInfo{Problem: "filter"}
	}
	if draft != nil {
		if _, err := service.RenderShadowrocketRules(draft.Template, ""); err != nil {
			return ShadowrocketFilterInfo{Problem: "filter"}
		}
		f.draft = draft
	}
	list, err := renderSRServers(c, f, false)
	if err != nil || !list.inputsCurrent(c) || !list.chains.current(c) || !list.publicationCurrent(c) || !f.current() || !subscriptionClientCurrent(c) || !list.personalCurrent(c) {
		return ShadowrocketFilterInfo{Problem: "unavailable"}
	}
	if inspect != "" && !slices.ContainsFunc(result.Sources, func(p srProvider) bool { return p.Source == inspect }) {
		return ShadowrocketFilterInfo{Problem: "filter"}
	}
	template, err := previewTemplate(draft)
	if err != nil {
		return ShadowrocketFilterInfo{Problem: "unavailable"}
	}
	if f.stale {
		result.Issues = append(result.Issues, "filter:reapprove")
	}
	if f.enabled && !list.rulesCovered(template) {
		result.Issues = append([]string{"rules:filter.target"}, result.Issues...)
	} else {
		result.Count = len(list.Proxies)
	}
	result.Excluded = f.excluded
	result.Deferred = f.deferred
	// The approval UI must warn about experimental candidates even before
	// approval, independently of the bounded per-proxy diagnostic list.
	for _, row := range list.personal {
		if row.Proxy["amnezia-wg-option"] != nil {
			result.Issues = append(result.Issues, "personal:experimentalAWG")
			break
		}
	}
	result.Issues = append(result.Issues, list.issues...)
	return result
}

// Retain the source until after conversion. The display index has no
// authority. Inspecting a single assigned feed is an explicit admin action.
func (l *shadowrocketList) filteredExternal(c *model.Client, link Link, label string, index int, fetch bool) {
	f := l.filter
	source := f.externalSource(link)
	start := len(l.origins)
	if link.Type == "external" {
		l.externalURI(link.Uri, label)
	} else {
		if f.preview != nil {
			f.preview.Sources = append(f.preview.Sources, srProvider{Source: source, Index: index})
		}
		inspect := f.preview != nil && f.inspect == source
		if !inspect && f.enabled && !f.sources[source] {
			l.exclude(label, "filter.source")
			return
		}
		if !inspect && !fetch {
			f.deferred++
			l.note(label, "deferred")
			return
		}
		if !subscriptionClientCurrent(c) || !f.current() {
			l.reject(label, "unavailable")
			return
		}
		l.remoteContent(util.GetExternalLinkExact(link.Uri), label)
	}
	for i := start; i < len(l.origins); i++ {
		l.origins[i] = source
	}
}

func (l *shadowrocketList) responseCurrent(c *model.Client, cfg service.ShadowrocketSettings) bool {
	if !subscriptionClientCurrent(c) || !l.inputsCurrent(c) || !l.chains.current(c) || !l.publicationCurrent(c) || !l.filter.current() {
		return false
	}
	now, err := (&service.SettingService{}).ShadowrocketSettings()
	return err == nil && now.Enabled && now == cfg && l.personalCurrent(c)
}

// HEAD, rules and the installation page must not contact a provider. A
// permitted deferred source can supply a list, never a named rule dependency.
func (l *shadowrocketList) usable(cfg service.ShadowrocketSettings) bool {
	if !l.filter.enabled {
		return true
	}
	return (len(l.Proxies) > 0 || l.filter.deferred > 0) && l.rulesCovered(cfg.Template)
}

func srDocumentAllowed(client *model.Client, cfg service.ShadowrocketSettings) bool {
	f, err := newSRFilterRun("", "", nil)
	if err != nil {
		return false
	}
	if !f.enabled {
		return true
	}
	l, err := renderSRServers(client, f, false)
	return err == nil && l.usable(cfg) && l.responseCurrent(client, cfg)
}
