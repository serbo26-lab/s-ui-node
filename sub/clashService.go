package sub

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/util"
	"github.com/alireza0/s-ui/warp"

	"gopkg.in/yaml.v3"
)

type ClashService struct {
	// These are set only on the request-local renderer.
	checks        *ClashCheckReport
	owners        clashOwners
	tunnels       []warp.Tunnel
	warpOnlyNodes map[uint]bool
	service.SettingService
	JsonService
	LinkService
}

const basicClashConfig = `mixed-port: 7890
allow-lan: false
mode: rule
log-level: info
external-controller: 127.0.0.1:9090
tun:
  enable: true
  stack: system
  auto-route: true
  auto-detect-interface: true
  dns-hijack:
    - any:53
dns:
  enable: true
  ipv6: false
  enhanced-mode: fake-ip
  fake-ip-range: 198.18.0.1/16
  default-nameserver:
    - 8.8.8.8
    - 1.1.1.1
  nameserver:
    - https://doh.pub/dns-query
    - https://1.0.0.1/dns-query
  fallback:
    - tcp://9.9.9.9:53
  fake-ip-filter:
    - "*.lan"
    - localhost
    - "*.local"
rules:
  - GEOIP,Private,DIRECT
  - MATCH,Proxy
`

const ProxyGroups = `- name: Proxy
  type: select
  proxies: []
- name: Auto
  type: url-test
  proxies: []
  url: http://www.gstatic.com/generate_204
  interval: 300
  tolerance: 50
`

// asBool reads a JSON bool without asserting. sing-box options reach here as
// map[string]interface{} straight from the database, where a key can be absent,
// null, or a string from an older schema -- and a bare assertion on any of
// those panics inside the subscription handler.
func asBool(v interface{}) bool {
	b, _ := v.(bool)
	return b
}

// scalar hands back a string, a number or a bool and nothing else. The nodes of
// an external subscription reach the converter the way their provider wrote
// them, and none of the Clash fields read through here holds an object or a
// list -- copied over untouched, yaml.Marshal writes the whole of it out and
// needs many times its size in memory to do so.
func scalar(v interface{}) interface{} {
	switch v.(type) {
	case string, bool, int, float64:
		return v
	}
	return nil
}

func (s *ClashService) GetClash(subId string) (*string, []string, error) {

	client, inDatas, err := s.getData(subId)
	if err != nil {
		return nil, nil, err
	}
	return s.renderClash(client, inDatas)
}

func (s *ClashService) renderClash(client *model.Client, inDatas []*model.Inbound) (*string, []string, error) {
	restorePinnedCertificates(inDatas)

	remote, err := nodes.NewClashSubscription(database.GetDB(), *client)
	if err != nil {
		return nil, nil, err
	}
	tunnels, err := warp.SubscriptionForClash(database.GetDB(), *client)
	if err != nil {
		return nil, nil, err
	}
	var owners clashOwners
	outbounds, outTags, err := s.getOutbounds(client.Config, append(inDatas, remote.Inbounds...), nodeRemark(&s.SettingService, client), owners.capture)
	if err != nil {
		return nil, nil, err
	}

	basicConfig, err := s.getClashConfig()
	if err != nil || len(basicConfig) == 0 {
		basicConfig = basicClashConfig
	}

	extOutbounds, _ := s.LinkService.getExternalOutbounds(&client.Links, true, append(clashTakenNames(basicConfig), *outTags...)...)
	*outbounds = append(*outbounds, extOutbounds...)
	renderer := *s
	renderer.owners, renderer.tunnels = owners, tunnels
	renderer.warpOnlyNodes = remote.WarpOnly
	resultStr, err := renderer.ConvertToClashMeta(outbounds, basicConfig)
	if err != nil {
		return nil, nil, err
	}

	updateInterval, _ := s.SettingService.GetSubUpdates()
	headers := util.GetHeaders(client, updateInterval)

	if !publicationCurrent(client, remote.Inbounds, remote.WarpOnly) {
		return nil, nil, errNoActiveSubscription
	}
	return &resultStr, headers, nil
}

// restorePinnedCertificates puts the server certificate back into the out_json
// of every pinned inbound. addTls omits it there because sing-box rejects a
// certificate alongside certificate_public_key_sha256, yet Clash's fingerprint
// hashes the whole certificate, not its public key, and so needs the
// certificate -- read from the server half, like prepareTls does for links.
// Lacking it, a self-signed inbound was served with skip-cert-verify and no
// pin. Only this request's copies change; nothing is written to the database.
func restorePinnedCertificates(inbounds []*model.Inbound) {
	for _, inbound := range inbounds {
		if inbound.Tls == nil {
			continue
		}
		var outJson, tlsServer map[string]interface{}
		if json.Unmarshal(inbound.OutJson, &outJson) != nil || json.Unmarshal(inbound.Tls.Server, &tlsServer) != nil {
			continue
		}
		tls, _ := outJson["tls"].(map[string]interface{})
		if tls["certificate_public_key_sha256"] == nil {
			continue
		}
		certPEM := util.CertPEMFromTLS(tlsServer)
		if certPEM == "" {
			continue
		}
		tls["certificate"] = certPEM
		if restored, err := json.Marshal(outJson); err == nil {
			inbound.OutJson = restored
		}
	}
}

// clashTakenNames returns the names that exist in a Clash profile before the
// nodes are put in: the policies Mihomo has built in, the default groups, and
// whatever proxies and groups the template defines. Mihomo keeps proxies and
// groups in a single namespace, so both count.
func clashTakenNames(basicConfig string) []string {
	names := []string{"DIRECT", "REJECT", "REJECT-DROP", "PASS", "PASS-RULE", "COMPATIBLE", "GLOBAL", "Proxy", "Auto"}
	var template map[string]interface{}
	if err := yaml.Unmarshal([]byte(basicConfig), &template); err != nil {
		return names
	}
	for _, key := range []string{"proxies", groupsKey} {
		for _, item := range proxyGroupList(template[key]) {
			if name, ok := item["name"].(string); ok {
				names = append(names, name)
			}
		}
	}
	return names
}

func (s *ClashService) getClashConfig() (string, error) {
	subClashExt, err := s.SettingService.GetSubClashExt()
	if err != nil {
		return "", err
	}

	return subClashExt, nil
}

// Map individual outbound fields without reading templates, policy or group settings.
func mapProxyFields(outbounds *[]map[string]any, owners clashOwners, defaultUdp bool) ([]any, []string, []chainProxy) {
	var origins []chainProxy
	var proxies []any
	proxyTags := make([]string, 0)

	for index, obMap := range *outbounds {
		proxy := mapProxy(obMap, defaultUdp)
		if proxy == nil {
			continue
		}

		tag := obMap["tag"].(string)
		if index < len(owners) && owners[index] != (clashOwner{}) {
			owner := owners[index]
			origins = append(origins, chainProxy{owner, proxy})
			if owner.nodeLabel != "" {
				tag = owner.nodeLabel
			}
		}
		proxies = append(proxies, proxy)
		proxyTags = append(proxyTags, tag)
	}

	return proxies, proxyTags, origins
}

func mapProxy(obMap map[string]any, defaultUdp bool) map[string]any {
	t, _ := obMap["type"].(string)
	if t == "selector" || t == "urltest" || t == "direct" {
		return nil
	}
	realm, viaRealm := obMap["realm"].(map[string]any)
	if transport, ok := obMap["transport"].(map[string]any); ok && transport["type"] == "quic" {
		return nil
	}

	proxy := make(map[string]any)
	proxy["name"] = obMap["tag"]
	proxy["type"] = t

	server, _ := obMap["server"].(string)
	proxy["server"] = util.NormalizeHost(server)

	proxy["port"] = scalar(obMap["server_port"])
	if viaRealm && !applyClashRealm(proxy, obMap, realm) {
		return nil
	}
	if !applyClashProtocol(proxy, obMap, t) {
		return nil
	}
	applyClashUDP(proxy, obMap, defaultUdp)
	tls, _ := obMap["tls"].(map[string]any)
	if tls != nil && tls["enabled"] != false {
		applyClashTLS(proxy, tls, t)
	} else {
		tls = nil
	}
	if transport, ok := obMap["transport"].(map[string]any); ok {
		applyClashTransport(proxy, transport, tls)
	}
	if mux, ok := obMap["multiplex"].(map[string]any); ok && mux["enabled"] == true {
		applyClashMultiplex(proxy, mux)
	}
	return proxy
}

func applyClashUDP(proxy, obMap map[string]any, defaultUdp bool) {
	// Mihomo keeps UDP off unless the proxy opts in
	if defaultUdp {
		switch proxy["type"] {
		case "vmess", "vless":
			proxy["udp"] = true
			proxy["packet-encoding"] = "xudp"
		case "trojan", "ss", "socks5", "anytls", "snell":
			proxy["udp"] = true
		}
	}
	applyClashPacketEncoding(proxy, obMap)
}

func applyClashProtocol(proxy, obMap map[string]any, t string) bool {
	switch t {
	case "vmess":
		proxy["uuid"] = scalar(obMap["uuid"])
		alterID, _ := obMap["alter_id"].(float64)
		proxy["alterId"] = int(alterID)
		proxy["cipher"] = "auto"
	case "vless":
		proxy["uuid"] = scalar(obMap["uuid"])
		if flow, ok := obMap["flow"].(string); ok {
			proxy["flow"] = flow
		}
		if encryption, ok := obMap["encryption"].(string); ok && encryption != "" {
			proxy["encryption"] = encryption
		}
	case "tuic":
		proxy["uuid"] = scalar(obMap["uuid"])
		proxy["password"] = scalar(obMap["password"])
		if congestion, ok := obMap["congestion_control"].(string); ok {
			proxy["congestion-controller"] = congestion
		}
		applyClashTUICOptions(proxy, obMap)
	case "trojan", "anytls":
		proxy["password"] = scalar(obMap["password"])
	case "socks", "http":
		if t == "socks" {
			proxy["type"] = "socks5"
		}
		proxy["username"] = scalar(obMap["username"])
		proxy["password"] = scalar(obMap["password"])
	case "hysteria", "hysteria2":
		applyClashHysteria(proxy, obMap, t)
	case "snell":
		applyClashSnellOptions(proxy, obMap)
	case "shadowsocks":
		applyClashShadowsocks(proxy, obMap)
	default:
		return false
	}
	return true
}

func applyClashShadowsocks(proxy, obMap map[string]any) {
	proxy["type"] = "ss"
	proxy["cipher"] = scalar(obMap["method"])
	proxy["password"] = scalar(obMap["password"])
	if network, ok := obMap["network"].(string); ok && network != "tcp" {
		proxy["udp"] = true
	}
	if uot, ok := obMap["udp_over_tcp"].(bool); ok && uot {
		proxy["udp-over-tcp"] = true
	}
}

func applyClashHysteria(proxy, obMap map[string]any, t string) {
	if _, ok := obMap["up_mbps"].(float64); ok {
		proxy["up"] = obMap["up_mbps"]
	}
	if _, ok := obMap["down_mbps"].(float64); ok {
		proxy["down"] = obMap["down_mbps"]
	}
	if t == "hysteria" {
		proxy["auth-str"] = scalar(obMap["auth_str"])
		if obfs, ok := obMap["obfs"].(string); ok {
			proxy["obfs"] = obfs
		}
	} else {
		applyClashHysteria2Options(proxy, obMap)
	}

	if portLists, ok := obMap["server_ports"].([]any); ok && len(portLists) > 0 {
		var ports []string
		for _, portList := range portLists {
			portRange, _ := portList.(string)
			ports = append(ports, strings.ReplaceAll(portRange, ":", "-"))
		}
		proxy["ports"] = strings.Join(ports, ",")
		applyClashHopInterval(proxy, obMap)
	}
}

func applyClashTLS(proxy, tls map[string]any, t string) {
	proxy["tls"] = scalar(tls["enabled"])

	switch t {
	case "hysteria", "hysteria2", "tuic":
		proxy["alpn"] = []string{"h3"}
	default:
		switch alpn := tls["alpn"].(type) {
		case []string, []any:
			proxy["alpn"] = proxyNames(alpn)
		}
	}
	applyClashTLSIdentity(proxy, tls)
	if sni, ok := tls["server_name"].(string); ok {
		if t == "vless" || t == "vmess" {
			proxy["servername"] = sni
		} else {
			proxy["sni"] = sni
		}
	}
	if insecure, ok := tls["insecure"].(bool); ok && insecure {
		proxy["skip-cert-verify"] = insecure
	}
	if fp := util.CertSha256Hex(util.CertPEMFromTLS(tls)); fp != "" {
		proxy["fingerprint"] = fp
	} else if pin, ok := tls["pinSHA256"].(string); ok && pin != "" {
		proxy["fingerprint"] = pin
	}
	applyClashECH(proxy, tls)
}

func applyClashECH(proxy, tls map[string]any) {
	if ech, ok := tls["ech"].(map[string]any); ok && asBool(ech["enabled"]) {
		// Mihomo takes the bare base64 ECHConfigList, without the PEM
		// armour lines the panel stores around it.
		echOpts := map[string]any{"enable": true}
		if config := util.ECHConfigBase64(ech["config"]); config != "" {
			echOpts["config"] = config
		}
		if name, ok := ech["query_server_name"].(string); ok && name != "" {
			echOpts["query-server-name"] = name
		}
		proxy["ech-opts"] = echOpts
	}
}

func applyClashTLSIdentity(proxy, tls map[string]any) {
	// Add reality if exists
	// Comma-ok on enabled as well: a config written by hand, or one
	// carried over from an older schema, can leave the key absent and
	// the bare assertion took the subscription endpoint down.
	if reality, ok := tls["reality"].(map[string]any); ok && asBool(reality["enabled"]) {
		realityOpts := make(map[string]any)
		if pbk, ok := reality["public_key"].(string); ok {
			realityOpts["public-key"] = pbk
		}
		if sid, ok := reality["short_id"].(string); ok {
			realityOpts["short-id"] = sid
		}
		proxy["reality-opts"] = realityOpts
	}
	if utls, ok := tls["utls"].(map[string]any); ok {
		if enabled, ok := utls["enabled"].(bool); ok && enabled {
			if fp, ok := utls["fingerprint"].(string); ok {
				proxy["client-fingerprint"] = fp
			}
		}
	}
}

func applyClashTransport(proxy, transport, tls map[string]any) {
	tt, _ := transport["type"].(string)
	switch tt {
	case "http":
		network, opts := clashHTTPTransportOptions(transport, tls != nil)
		proxy["network"] = network
		proxy[network+"-opts"] = opts
	case "ws", "httpupgrade":
		proxy["network"] = "ws"
		applyClashWebSocket(proxy, transport, tls, tt)
	case "xhttp":
		proxy["network"] = "xhttp"
		proxy["xhttp-opts"] = xhttpOptsFromTransport(transport)
	case "grpc":
		proxy["network"] = "grpc"
		grpcOpts := make(map[string]any)
		if serviceName, ok := transport["service_name"].(string); ok {
			grpcOpts["grpc-service-name"] = serviceName
		}
		proxy["grpc-opts"] = grpcOpts
	}
}

func applyClashWebSocket(proxy, transport, tls map[string]any, tt string) {
	wsOpts := make(map[string]any)
	if path, ok := transport["path"].(string); ok {
		wsOpts["path"] = path
	}
	wsHeaders := clashWSHeaders(transport, tls)
	if len(wsHeaders) > 0 {
		wsOpts["headers"] = wsHeaders
	}
	if ed, ok := transport["early_data_header_name"].(string); ok {
		wsOpts["early-data-header-name"] = ed
	}
	// Without max-early-data the client ignores the header name.
	if maxED, ok := transport["max_early_data"].(float64); ok && maxED > 0 {
		wsOpts["max-early-data"] = int(maxED)
	}
	if tt == "httpupgrade" {
		wsOpts["v2ray-http-upgrade"] = true
	}
	proxy["ws-opts"] = wsOpts
}

func clashWSHeaders(transport, tls map[string]any) map[string]any {
	wsHeaders := make(map[string]any)
	// A server may require any of the headers. Clash takes one value
	// for each, so the first one of a list is used. Host is spelled one
	// way so the fallback below cannot add a second one.
	headers, _ := transport["headers"].(map[string]any)
	for name, value := range headers {
		if strings.EqualFold(name, "Host") {
			name = "Host"
		}
		if values, ok := value.([]any); ok {
			if len(values) == 0 {
				continue
			}
			value = values[0]
		}
		wsHeaders[name] = scalar(value)
	}
	if _, hasHost := wsHeaders["Host"]; !hasHost {
		host, _ := transport["host"].(string)
		if host == "" {
			host, _ = tls["server_name"].(string)
		}
		if host != "" {
			wsHeaders["Host"] = host
		}
	}

	return wsHeaders
}

func applyClashMultiplex(proxy, mux map[string]any) {
	smux := make(map[string]any)
	smux["enabled"] = true
	if protocol, ok := mux["protocol"].(string); ok {
		smux["protocol"] = protocol
	}
	if _, ok := mux["max_connections"].(float64); ok {
		smux["max-connections"] = mux["max_connections"]
	}
	if _, ok := mux["min_streams"].(float64); ok {
		smux["min-streams"] = mux["min_streams"]
	}
	if _, ok := mux["max_streams"].(float64); ok {
		smux["max-streams"] = mux["max_streams"]
	}
	if _, ok := mux["padding"].(bool); ok {
		smux["padding"] = mux["padding"]
	}
	if brutal, ok := mux["brutal"].(map[string]any); ok && brutal["enabled"] == true {
		brutalOpts := make(map[string]any)
		brutalOpts["enabled"] = true
		if _, ok := brutal["up_mbps"].(float64); ok {
			brutalOpts["up"] = brutal["up_mbps"]
		}
		if _, ok := brutal["down_mbps"].(float64); ok {
			brutalOpts["down"] = brutal["down_mbps"]
		}
		smux["brutal-opts"] = brutalOpts
	}
	proxy["smux"] = smux
}

func (s *ClashService) ConvertToClashMeta(outbounds *[]map[string]interface{}, basicConfig string) (string, error) {
	defaultUdp, _ := s.SettingService.GetSubClashUdp()
	proxies, proxyTags, origins := mapProxyFields(outbounds, s.owners, defaultUdp)
	// Merge proxies and proxy groups if exist
	var output map[string]interface{}
	err := yaml.Unmarshal([]byte(basicConfig), &output)
	if err != nil {
		logger.Error(err.Error())
	}

	checks := s.SettingService.GetClashChecks()
	canShare := checks.Enabled && supportsSharedChecks(output)
	// Reserve the template's names before appending generated connections.
	// Origins reference these same maps, so a chain keeps the renamed target.
	noDefGrp, _ := s.SettingService.GetSubClashNoDefGrp()
	taken := clashNames(output, !noDefGrp)
	for i, tag := range proxyTags {
		name := uniqueOutboundTag(tag, taken)
		taken[name] = true
		proxies[i].(map[string]any)["name"] = name
		proxyTags[i] = name
	}
	if p, ok := output["proxies"].([]interface{}); ok {
		output["proxies"] = append(p, proxies...)
	} else {
		output["proxies"] = proxies
	}

	recovery := make(map[string]bool)
	proxyTags, manual, aliases := s.assignNodeNames(output, proxyTags, origins, !noDefGrp, recovery)
	sprtAll, _ := s.SettingService.GetSubClashSprtAll()
	if err := buildProxyGroups(output, proxyTags, noDefGrp, sprtAll, manual); err != nil {
		return "", err
	}
	resolveClashSelections(output, aliases)
	pairs := addWarpRecovery(output, recovery)

	report := ClashCheckReport{Status: "off"}
	if checks.Enabled {
		report.Status = "template"
		if canShare && noDefGrp {
			report = shareClashChecks(output, checks, pairs)
		}
	}
	if s.checks != nil {
		*s.checks = report
	}
	result, err := yaml.Marshal(output)
	if err != nil {
		return "", err
	}
	return string(result), nil
}

func (s *ClashService) assignNodeNames(output map[string]any, proxyTags []string, origins []chainProxy, defaults bool, recovery map[string]bool) ([]string, []string, map[string]string) {
	labels := nodeLabels{}
	for _, origin := range origins {
		if origin.owner.nodeLabel != "" {
			labels[origin.proxy["name"].(string)] = nodeLabel{name: origin.owner.nodeLabel}
		}
	}
	manual := addTunnels(output, origins, s.tunnels, labels, recovery)
	proxyTags = omitWarpOnlyDirect(output, proxyTags, origins, s.warpOnlyNodes)
	directCount := len(proxyTags)
	proxyTags = append(proxyTags, manual...)
	renamed := labels.number(proxyTags, clashNames(output, defaults))
	for _, proxy := range proxyGroupList(output["proxies"]) {
		renameField(proxy, "name", renamed)
	}
	aliases := labels.aliases(renamed)
	renameClashTargets(output, aliases)
	return proxyTags, proxyTags[directCount:], aliases
}

func buildProxyGroups(output map[string]interface{}, proxyTags []string, noDefGrp, sprtAll bool, manual []string) error {
	customGroups := proxyGroupList(output[groupsKey])
	proxyGroups := mergeProxyGroups(nil, customGroups)
	all := clashProxyNames(output)

	if !noDefGrp {
		var defaults []map[string]interface{}
		if err := yaml.Unmarshal([]byte(ProxyGroups), &defaults); err != nil {
			return err
		}
		proxyGroups = mergeProxyGroups(defaultClashGroups(defaults, customGroups, proxyTags, manual), customGroups)
	} else if len(proxyGroups) == 0 && len(manual) > 0 {
		// Keep the historical manual selector for an otherwise empty template.
		proxyGroups = append(proxyGroups, map[string]any{
			"name": uniqueGroupName(proxyGroups, all), "type": "select", "proxies": manual,
		})
	}

	known := clashKnownNames(output["proxies"], proxyGroups)
	if len(proxyGroups) > 0 || !noDefGrp {
		if err := resolveProxyGroupTags(proxyGroups, proxyTags, all, sprtAll, len(manual) > 0, hasClashProviders(output), known); err != nil {
			return err
		}
		output[groupsKey] = proxyGroups
	}
	dropRulesWithUnknownTarget(output, known)
	return nil
}

func clashProxyNames(output map[string]any) []string {
	var names []string
	for _, proxy := range proxyGroupList(output["proxies"]) {
		if name, ok := proxy["name"].(string); ok {
			names = append(names, name)
		}
	}
	return names
}

func defaultClashGroups(defaults, custom []map[string]any, tags, manual []string) []map[string]any {
	defaults[0]["proxies"] = tags
	if hasGroupNamed(custom, "Auto") {
		return defaults[:1]
	}
	// The panel's implicit Auto remains direct-only. A custom Auto (above)
	// is resolved exactly like any other explicitly configured group.
	direct := slices.DeleteFunc(slices.Clone(tags), func(name string) bool {
		return slices.Contains(manual, name)
	})
	if len(direct) == 0 {
		defaults[1]["proxies"] = []string{"REJECT"}
	} else {
		defaults[1]["proxies"] = direct
	}
	if len(manual) == 0 || len(direct) > 0 {
		defaults[0]["proxies"] = append([]string{"Auto"}, tags...)
	}
	return defaults
}

// clashBuiltinTargets are the names Mihomo defines itself, so a group or a
// rule may point at them whatever proxies the client has.
var clashBuiltinTargets = map[string]bool{
	"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true, "COMPATIBLE": true, "GLOBAL": true,
}

// clashKnownNames collects every name a group member or a rule target can
// resolve to in this client's profile: its proxies (the template's own and the
// ones built for the client), its proxy groups and Mihomo's built-in targets.
// One template serves every client, and a client with access to fewer inbounds
// lacks some of the proxies it names; Mihomo rejects the whole profile over a
// single unknown name.
func clashKnownNames(proxies interface{}, groups []map[string]interface{}) map[string]bool {
	known := make(map[string]bool)
	if list, ok := proxies.([]interface{}); ok {
		for _, item := range list {
			if proxy, ok := item.(map[string]interface{}); ok {
				if name, ok := proxy["name"].(string); ok {
					known[name] = true
				}
			}
		}
	}
	for _, group := range groups {
		if name, ok := group["name"].(string); ok {
			known[name] = true
		}
	}
	return known
}

func isKnownClashName(name string, known map[string]bool) bool {
	return known[name] || clashBuiltinTargets[strings.ToUpper(name)]
}

// dropRulesWithUnknownTarget removes the rules that send traffic to a name this
// client's profile does not define, so that traffic falls through to the rules
// after them. A MATCH rule is left alone: without it everything unmatched would
// go out directly, and a profile that fails to load says more than one that
// quietly stops proxying.
func dropRulesWithUnknownTarget(output map[string]interface{}, known map[string]bool) {
	if rules, ok := output["rules"].([]interface{}); ok {
		output["rules"] = rulesWithKnownTarget(rules, known)
	}
	if subRules, ok := output["sub-rules"].(map[string]interface{}); ok {
		for name, list := range subRules {
			if rules, ok := list.([]interface{}); ok {
				subRules[name] = rulesWithKnownTarget(rules, known)
			}
		}
	}
}

func rulesWithKnownTarget(rules []interface{}, known map[string]bool) []interface{} {
	kept := make([]interface{}, 0, len(rules))
	for _, item := range rules {
		if rule, ok := item.(string); ok {
			if target := clashRuleTarget(rule); target != "" && !isKnownClashName(target, known) {
				continue
			}
		}
		kept = append(kept, item)
	}
	return kept
}

// Keep MATCH even when its destination is unavailable. SUB-RULE names
// another list rather than an outbound.
func clashRuleTarget(rule string) string {
	fields := strings.Split(rule, ",")
	if index := clashTargetIndex(fields); index >= 2 {
		return strings.TrimSpace(fields[index])
	}
	return ""
}

func clashTargetIndex(fields []string) int {
	if len(fields) < 2 {
		return -1
	}
	tp := strings.ToUpper(strings.TrimSpace(fields[0]))
	if tp == "MATCH" && len(fields) == 2 {
		return 1
	}
	if len(fields) < 3 || tp == "MATCH" || tp == "SUB-RULE" {
		return -1
	}

	// Like Mihomo's ParseRulePayload, take the last field for conditions
	// that may contain commas. These rules have no trailing options.
	switch tp {
	case "AND", "OR", "NOT", "DOMAIN-REGEX", "PROCESS-NAME-REGEX", "PROCESS-PATH-REGEX":
		return len(fields) - 1
	}

	// Preserve the panel's handling of unknown extensions and misspelled
	// options. Reinterpreting a previously dropped rule could change a route.
	for i := len(fields) - 1; i >= 2; i-- {
		field := strings.TrimSpace(fields[i])
		if !strings.EqualFold(field, "no-resolve") && !strings.EqualFold(field, "src") {
			return i
		}
	}

	// Only option-like fields remain. For known positional rules the third
	// field is still a destination, even if it is named "src" or "no-resolve".
	switch tp {
	case "DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "DOMAIN-WILDCARD", "GEOSITE",
		"GEOIP", "SRC-GEOIP", "IP-ASN", "SRC-IP-ASN", "IP-CIDR", "IP-CIDR6", "SRC-IP-CIDR",
		"IP-SUFFIX", "SRC-IP-SUFFIX", "SRC-PORT", "DST-PORT", "IN-PORT", "DSCP",
		"PROCESS-NAME", "PROCESS-PATH", "PROCESS-NAME-WILDCARD", "PROCESS-PATH-WILDCARD",
		"NETWORK", "UID", "IN-TYPE", "IN-USER", "IN-NAME", "REMATCH-NAME", "RULE-SET":
		return 2
	}
	return -1
}

func proxyGroupList(pg interface{}) []map[string]interface{} {
	switch list := pg.(type) {
	case []map[string]interface{}:
		return list
	case []interface{}:
		groups := make([]map[string]interface{}, 0, len(list))
		for _, item := range list {
			if group, ok := item.(map[string]interface{}); ok {
				groups = append(groups, group)
			}
		}
		return groups
	}
	return nil
}

func mergeProxyGroups(base, extra []map[string]interface{}) []map[string]interface{} {
	groups := make([]map[string]interface{}, 0, len(base)+len(extra))
	index := make(map[string]int)

	for _, group := range append(base, extra...) {
		if gname, ok := group["name"].(string); ok {
			if i, exists := index[gname]; exists {
				mergeProxyGroup(groups[i], group)
				continue
			}
			index[gname] = len(groups)
		}
		groups = append(groups, group)
	}
	return groups
}

func mergeProxyGroup(dst, src map[string]interface{}) {
	for key, value := range src {
		switch key {
		case "name":
			continue
		case "proxies":
			dst["proxies"] = appendProxyNames(proxyNames(dst["proxies"]), proxyNames(value))
		default:
			if _, exists := dst[key]; !exists {
				dst[key] = value
			}
		}
	}
}

func resolveProxyGroupTags(groups []map[string]any, proxyTags, all []string, sprtAll, strict, providers bool, known map[string]bool) error {
	for _, group := range groups {
		proxies, filtered, err := resolveGroupSources(group, proxyTags, all, sprtAll)
		if err != nil {
			return err
		}
		resolveEmptyFallback(group, all, filtered)
		proxies = usableGroupNames(group, proxies, proxyTags, sprtAll, strict || filtered, providers, known)
		if len(proxies) > 0 || sprtAll {
			group["proxies"] = proxies
		} else {
			delete(group, "proxies")
		}
	}
	return nil
}

// The legacy panel filter selects generated names, whereas include-all-proxies
// also selects template proxies. Explicit members are retained unless excluded.
func resolveGroupSources(group map[string]any, tags, all []string, sprtAll bool) ([]string, bool, error) {
	filter, _ := group["filter"].(string)
	exclude, _ := group["exclude-filter"].(string)
	native := includesAllProxies(group)
	matched, err := service.MatchClashNames(tags, filter)
	if err != nil {
		return nil, false, err
	}
	proxies := proxyNames(group["proxies"])
	if sprtAll {
		proxies = expandAllProxyTag(proxies, matched)
	}
	if native {
		group["proxies"] = proxies
		if err := expandIncluded(group, all); err != nil {
			return nil, false, err
		}
		proxies = proxyNames(group["proxies"])
	} else if filter != "" {
		proxies = appendProxyNames(proxies, matched)
	}
	proxies, err = excludeGroupNames(proxies, exclude)
	return proxies, native || filter != "" || exclude != "", err
}

func excludeGroupNames(names []string, exclude string) ([]string, error) {
	if exclude == "" {
		return names, nil
	}
	matched, err := service.MatchClashNames(names, exclude)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(names, func(name string) bool {
		return slices.Contains(matched, name)
	}), nil
}

// A per-client subscription can lack the fallback proxy named in a shared
// template. Never leave a dangling reference or implicitly fall back to direct
// when a dynamic group has no matching member.
func resolveEmptyFallback(group map[string]any, all []string, filtered bool) {
	fallback, _ := group[emptyFallbackKey].(string)
	if fallback == "" {
		if filtered {
			group[emptyFallbackKey] = "REJECT"
		}
		return
	}
	if !slices.Contains(all, fallback) && (fallback == "GLOBAL" || !clashBuiltinTargets[fallback]) {
		group[emptyFallbackKey] = "REJECT"
	}
}

func hasClashProviders(output map[string]any) bool {
	providers, _ := output["proxy-providers"].(map[string]any)
	return len(providers) > 0
}

func hasNativeSources(group map[string]any, providers bool) bool {
	return includesAllProxies(group) || (providers && asBool(group["include-all-providers"])) || len(proxyNames(group["use"])) > 0
}

func expandAllProxyTag(proxies []string, proxyTags []string) []string {
	// Gather every name first and deduplicate at the end: appendProxyNames
	// builds a fresh map and slice per call, so one call per name is quadratic.
	names := make([]string, 0, len(proxies)+len(proxyTags))
	expanded := false
	for _, proxy := range proxies {
		if !strings.EqualFold(proxy, "all") {
			names = append(names, proxy)
		} else if !expanded {
			// Only the first "all" counts; another one adds no new tag.
			names = append(names, proxyTags...)
			expanded = true
		}
	}
	return appendProxyNames(nil, names)
}

func proxyNames(value interface{}) []string {
	switch list := value.(type) {
	case []string:
		return append([]string(nil), list...)
	case []interface{}:
		proxies := make([]string, 0, len(list))
		for _, item := range list {
			if name, ok := item.(string); ok {
				proxies = append(proxies, name)
			}
		}
		return proxies
	}
	return nil
}

func appendProxyNames(proxies []string, names []string) []string {
	seen := make(map[string]bool, len(proxies)+len(names))
	result := make([]string, 0, len(proxies)+len(names))
	for _, name := range append(proxies, names...) {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		result = append(result, name)
	}
	return result
}

func hasGroupNamed(groups []map[string]interface{}, name string) bool {
	for _, group := range groups {
		if gname, ok := group["name"].(string); ok && gname == name {
			return true
		}
	}
	return false
}

func usableGroupNames(group map[string]any, proxies, proxyTags []string, sprtAll, strict, providers bool, known map[string]bool) []string {
	kept := proxies[:0]
	for _, name := range proxies {
		// With "Support 'all'" off, a literal "all" is the client's to read.
		if isKnownClashName(name, known) || (!sprtAll && strings.EqualFold(name, "all")) {
			kept = append(kept, name)
		}
	}
	proxies = kept
	if len(proxies) == 0 && !hasNativeSources(group, providers) {
		// resolveEmptyFallback already checked the explicit choice for this client.
		if fallback, _ := group[emptyFallbackKey].(string); fallback != "" {
			return []string{fallback}
		}
		if !strict && len(proxyTags) > 0 && group["filter"] == nil && !asBool(group["include-all-providers"]) {
			return append([]string(nil), proxyTags...)
		}
		return []string{"REJECT"}
	}
	return proxies
}
