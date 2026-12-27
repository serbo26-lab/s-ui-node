package sub

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/util"
)

const defaultJson = `
{
  "inbounds": [
    {
      "type": "tun",
      "address": [
				"172.19.0.1/30",
				"fdfe:dcba:9876::1/126"
			],
      "mtu": 9000,
      "auto_route": true,
      "strict_route": false,
      "endpoint_independent_nat": false,
      "stack": "system",
      "platform": {
        "http_proxy": {
          "enabled": true,
          "server": "127.0.0.1",
          "server_port": 2080
        }
      }
    },
    {
      "type": "mixed",
      "listen": "127.0.0.1",
      "listen_port": 2080,
      "users": []
    }
  ]
}
`

type JsonService struct {
	service.SettingService
	LinkService
}

func (j *JsonService) GetJson(subId string, format string) (*string, []string, error) {
	client, inDatas, err := j.getData(subId)
	if err != nil {
		return nil, nil, err
	}
	return j.renderJSON(client, inDatas)
}

func (j *JsonService) renderJSON(client *model.Client, inDatas []*model.Inbound) (*string, []string, error) {
	var jsonConfig map[string]interface{}

	remote, err := nodes.NewNativeSubscription(database.GetDB(), *client)
	if err != nil {
		return nil, nil, err
	}
	reserved := []string{"direct", "auto", "proxy"}
	outbounds, outTags, labels, err := j.nativeOutbounds(client, inDatas, remote, reserved)
	if err != nil {
		return nil, nil, err
	}
	renamed := labels.number(*outTags, outboundTagSet(*outbounds))

	// Transport layers also occupy tags, even when they are not selectable.
	for _, outbound := range *outbounds {
		renameField(outbound, "tag", renamed)
		if tag, ok := outbound["tag"].(string); ok {
			reserved = append(reserved, tag)
		}
	}
	extOutbounds, extTags := j.LinkService.getExternalOutbounds(&client.Links, false, reserved...)
	*outbounds = append(*outbounds, extOutbounds...)
	*outTags = append(*outTags, extTags...)

	j.addDefaultOutbounds(outbounds, outTags)

	err = json.Unmarshal([]byte(defaultJson), &jsonConfig)
	if err != nil {
		return nil, nil, err
	}

	jsonConfig["outbounds"] = outbounds

	// Add other objects from settings
	j.addOthers(&jsonConfig, outboundTagSet(*outbounds), labels.aliases(renamed))

	result, _ := json.MarshalIndent(jsonConfig, "", "  ")
	resultStr := string(result)

	updateInterval, _ := j.SettingService.GetSubUpdates()
	headers := util.GetHeaders(client, updateInterval)

	if !publicationCurrent(client, remote.Inbounds, remote.WarpOnly) {
		return nil, nil, errNoActiveSubscription
	}
	return &resultStr, headers, nil
}

func (j *JsonService) nativeOutbounds(client *model.Client, inDatas []*model.Inbound, remote *nodes.NativeSubscription, reserved []string) (*[]map[string]any, *[]string, nodeLabels, error) {
	labels := nodeLabels{}
	capture := func(in *model.Inbound, out map[string]any, tags map[string]bool, label string) bool {
		if !remote.Capture(in, out, tags, label) {
			return false
		}
		if in.SourceNodeID != 0 {
			labels[out["tag"].(string)] = nodeLabel{name: label}
		}
		return true
	}
	outbounds, outTags, err := j.getOutbounds(client.Config, append(inDatas, remote.Inbounds...), nodeRemark(&j.SettingService, client), capture, reserved...)
	if err != nil {
		return nil, nil, nil, err
	}

	remote.AddTransports(outbounds, outTags, func(label string, taken map[string]bool) string {
		tag := uniqueOutboundTag(label, taken)
		labels[tag] = nodeLabel{name: label}
		return tag
	})
	return outbounds, outTags, labels, nil
}

// uniqueOutboundTag keeps a name as the operator wrote it, falling back to a
// numbered suffix only when that name is already in use. sing-box and clash
// both reject duplicate tags.
func uniqueOutboundTag(tag string, taken map[string]bool) string {
	if !taken[tag] {
		return tag
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%d", tag, i)
		if !taken[candidate] {
			return candidate
		}
	}
}

// nodeRemark is the remark node names are prefixed with: the client's own, or
// none when the subRemarkPrefix setting turns the prefix off.
func nodeRemark(settings *service.SettingService, client *model.Client) string {
	if !settings.SubRemarkPrefix(database.GetDB()) {
		return ""
	}
	return client.Remark
}

func (j *JsonService) getData(subId string) (*model.Client, []*model.Inbound, error) {
	client, err := (&SubService{}).getClientBySubId(subId)
	if err != nil {
		return nil, nil, err
	}
	inbounds, err := subscriptionInbounds(client)
	return client, inbounds, err
}

func subscriptionInbounds(client *model.Client) ([]*model.Inbound, error) {
	var clientInbounds []uint
	if err := json.Unmarshal(client.Inbounds, &clientInbounds); err != nil {
		return nil, err
	}
	var inbounds []*model.Inbound
	err := database.GetDB().Model(model.Inbound{}).Preload("Tls").Where("id in ? AND enable = ?", clientInbounds, true).Find(&inbounds).Error
	return inbounds, err
}

// applyDefaultHost gives a ws or httpupgrade outbound the Host its link carries.
func applyDefaultHost(out map[string]interface{}) {
	tls, _ := out["tls"].(map[string]interface{})
	transport, _ := out["transport"].(map[string]interface{})
	if host := util.DefaultTransportHost(transport, tls); host != "" {
		out["transport"] = util.SetTransportHost(transport, host)
	}
}

// Keep the configured label separate from the unique direct tag. A chain
// resolves collisions after its full label has been assembled.
type outboundCapture func(*model.Inbound, map[string]any, map[string]bool, string) bool

func (j *JsonService) getOutbounds(clientConfig json.RawMessage, inbounds []*model.Inbound, clientRemark string, selectable outboundCapture, reserved ...string) (*[]map[string]interface{}, *[]string, error) {
	return j.decodeOutbounds(json.Unmarshal, clientConfig, inbounds, clientRemark, selectable, reserved...)
}

// The Shadowrocket projection needs exact numeric tokens until protocol
// selection. Other formats retain the default encoding/json number types.
func (j *JsonService) decodeOutbounds(
	decode func([]byte, any) error, clientConfig json.RawMessage, inbounds []*model.Inbound,
	clientRemark string, selectable outboundCapture,
	reserved ...string,
) (*[]map[string]interface{}, *[]string, error) {
	var outbounds []map[string]interface{}
	var configs map[string]interface{}
	var outTags []string
	takenTags := make(map[string]bool)
	for _, name := range reserved {
		takenTags[name] = true
	}
	err := decode(clientConfig, &configs)
	if err != nil {
		return nil, nil, err
	}
	emit := func(inbound *model.Inbound, outbound map[string]interface{}, label string) {
		tag := uniqueOutboundTag(label, takenTags)
		takenTags[tag] = true
		outbound["tag"] = tag
		if selectable != nil && !selectable(inbound, outbound, takenTags, label) {
			return
		}
		outTags = append(outTags, tag)
		outbounds = append(outbounds, outbound)
	}
	push := func(in *model.Inbound, out map[string]any, label string) {
		if in.Type != "mixed" {
			emit(in, out, label)
			return
		}
		socks, http := label, label
		if in.SourceNodeID == 0 {
			tag := uniqueOutboundTag(label, takenTags)
			takenTags[tag] = true
			socks, http = tag+"-socks", tag+"-http"
		}
		other := maps.Clone(out)
		out["type"], other["type"] = "socks", "http"
		emit(in, out, socks)
		emit(in, other, http)
	}
	for _, inData := range inbounds {
		if len(inData.OutJson) < 5 {
			continue
		}
		var outbound map[string]interface{}
		err = decode(inData.OutJson, &outbound)
		if err != nil {
			return nil, nil, err
		}
		if err := applyClientOutboundConfig(inData, configs, outbound); err != nil {
			return nil, nil, err
		}
		if err := expandOutboundAddresses(inData, outbound, clientRemark, push); err != nil {
			return nil, nil, err
		}
	}
	return &outbounds, &outTags, nil
}

func (j *JsonService) addDefaultOutbounds(outbounds *[]map[string]interface{}, outTags *[]string) {
	if len(*outTags) == 0 {
		// During recovery there may be no confirmed routes. An empty
		// urltest is invalid. Keep template targets without a direct exit.
		*outbounds = []map[string]any{
			{"tag": "proxy", "type": "block"},
			{"tag": "auto", "type": "block"},
			{"tag": "direct", "type": "block"},
		}
		return
	}
	outbound := []map[string]interface{}{
		{
			"outbounds": append([]string{"auto", "direct"}, *outTags...),
			"tag":       "proxy",
			"type":      "selector",
		},
		{
			"tag":       "auto",
			"type":      "urltest",
			"outbounds": outTags,
			"url":       "https://www.gstatic.com/generate_204",
			"interval":  "10m",
			"tolerance": 50,
		},
		{
			"type": "direct",
			"tag":  "direct",
		},
	}
	*outbounds = append(outbound, *outbounds...)
}

// outboundTagSet collects the tags of the outbounds built for a client.
func outboundTagSet(outbounds []map[string]interface{}) map[string]bool {
	tags := make(map[string]bool, len(outbounds))
	for _, outbound := range outbounds {
		if tag, ok := outbound["tag"].(string); ok {
			tags[tag] = true
		}
	}
	return tags
}

// rulesWithKnownOutbound drops the template rules that route to an outbound
// this client does not have, so that traffic falls through to the rules after
// them and to final. One template serves every client, a client with access
// to fewer inbounds lacks some of the outbounds it names, and sing-box refuses
// the whole config over a single unknown one.
func rulesWithKnownOutbound(rules []interface{}, tags map[string]bool) []interface{} {
	kept := make([]interface{}, 0, len(rules))
	for _, item := range rules {
		if rule, ok := item.(map[string]interface{}); ok {
			if outbound, ok := rule["outbound"].(string); ok && !tags[outbound] {
				continue
			}
		}
		kept = append(kept, item)
	}
	return kept
}

func (j *JsonService) addOthers(jsonConfig *map[string]interface{}, outboundTags map[string]bool, aliases map[string]string) error {
	// Default routing rules, used only when the template doesn't define its own.
	// When the template provides `rules`, they are used verbatim so the user has
	// full control over ordering (e.g. rules before sniff) and which rules exist.
	defaultRules := []interface{}{
		map[string]interface{}{
			"action": "sniff",
		},
		map[string]interface{}{
			"clash_mode": "Direct",
			"action":     "route",
			"outbound":   "direct",
		},
		map[string]interface{}{
			"clash_mode": "Global",
			"action":     "route",
			"outbound":   "proxy",
		},
	}
	route := map[string]interface{}{
		"auto_detect_interface": true,
		"final":                 "proxy",
		"rules":                 defaultRules,
	}

	othersStr, err := j.SettingService.GetSubJsonExt()
	if err != nil {
		return err
	}
	if len(othersStr) == 0 {
		(*jsonConfig)["route"] = route
		return nil
	}
	var othersJson map[string]interface{}
	err = json.Unmarshal([]byte(othersStr), &othersJson)
	if err != nil {
		return err
	}
	renameJSONTargets(othersJson, aliases)
	if _, ok := othersJson["log"]; ok {
		(*jsonConfig)["log"] = othersJson["log"]
	}
	if _, ok := othersJson["dns"]; ok {
		(*jsonConfig)["dns"] = othersJson["dns"]
	}
	if _, ok := othersJson["inbounds"]; ok {
		(*jsonConfig)["inbounds"] = othersJson["inbounds"]
	}
	if _, ok := othersJson["experimental"]; ok {
		(*jsonConfig)["experimental"] = othersJson["experimental"]
	}
	if _, ok := othersJson["rule_set"]; ok {
		route["rule_set"] = othersJson["rule_set"]
	}
	j.addHTTPClients(jsonConfig, route, othersJson)
	if settingRules, ok := othersJson["rules"].([]interface{}); ok {
		route["rules"] = rulesWithKnownOutbound(settingRules, outboundTags)
	}
	if defaultDomainResolver, ok := othersJson["default_domain_resolver"].(string); ok && defaultDomainResolver != "" {
		route["default_domain_resolver"] = defaultDomainResolver
	} else if fallback := fallbackDomainResolver(othersJson); fallback != "" {
		// With more than one DNS server and no resolver named for dial fields,
		// sing-box has to guess which one resolves outbound server domains and
		// reports the guess as deprecated. The template's final server is the
		// one it would have to fall back to anyway.
		route["default_domain_resolver"] = fallback
	}
	if v, ok := othersJson["override_android_vpn"]; ok {
		route["override_android_vpn"] = v
	}
	// An unknown final keeps the default, "proxy".
	if final, ok := othersJson["final"].(string); ok && final != "" && outboundTags[final] {
		route["final"] = final
	}
	(*jsonConfig)["route"] = route

	return nil
}

// fallbackDomainResolver returns the DNS server dial fields should resolve
// through when the template names none, or "" when the config has too few
// servers for the choice to matter.
func fallbackDomainResolver(othersJson map[string]interface{}) string {
	dns, ok := othersJson["dns"].(map[string]interface{})
	if !ok {
		return ""
	}
	servers, ok := dns["servers"].([]interface{})
	if !ok || len(servers) < 2 {
		return ""
	}
	if final, ok := dns["final"].(string); ok && final != "" {
		return final
	}
	// No final server either: the first one is what sing-box treats as default.
	if first, ok := servers[0].(map[string]interface{}); ok {
		tag, _ := first["tag"].(string)
		return tag
	}
	return ""
}

// defaultHTTPClientTag names the HTTP client the generated config declares for
// downloading remote rule-sets.
const defaultHTTPClientTag = "default"

// addHTTPClients carries the template's HTTP clients across and, when the
// config downloads remote rule-sets without naming a client for them, declares
// one. Left implicit, sing-box 1.14 falls back to the default outbound and
// reports the fallback as deprecated; an explicit client says the same thing
// and keeps the client's log clean.
func (j *JsonService) addHTTPClients(jsonConfig *map[string]interface{}, route map[string]interface{}, othersJson map[string]interface{}) {
	if clients, ok := othersJson["http_clients"]; ok {
		(*jsonConfig)["http_clients"] = clients
	}
	if defaultClient, ok := othersJson["default_http_client"].(string); ok && defaultClient != "" {
		route["default_http_client"] = defaultClient
		return
	}
	// A template that brings its own clients decides for itself.
	if _, ok := (*jsonConfig)["http_clients"]; ok {
		return
	}
	if !needsDefaultHTTPClient(route) {
		return
	}
	(*jsonConfig)["http_clients"] = []interface{}{
		map[string]interface{}{"tag": defaultHTTPClientTag},
	}
	route["default_http_client"] = defaultHTTPClientTag
}

// needsDefaultHTTPClient reports whether any remote rule-set would fall back to
// the implicit default HTTP client.
func needsDefaultHTTPClient(route map[string]interface{}) bool {
	ruleSets, ok := route["rule_set"].([]interface{})
	if !ok {
		return false
	}
	for _, entry := range ruleSets {
		ruleSet, isObject := entry.(map[string]interface{})
		if !isObject {
			continue
		}
		if ruleSetType, _ := ruleSet["type"].(string); ruleSetType != "remote" {
			continue
		}
		if _, hasClient := ruleSet["http_client"]; !hasClient {
			return true
		}
	}
	return false
}

func applyClientOutboundConfig(inData *model.Inbound, configs, outbound map[string]interface{}) error {
	protocol, _ := outbound["type"].(string)
	if protocol == "naive" {
		util.StripNaiveTls(outbound)
	}

	// Shadowsocks
	if protocol == "shadowsocks" {
		return applyShadowsocksOutbound(inData, configs, outbound)
	}
	config, _ := configs[protocol].(map[string]interface{})
	for key, value := range config {
		if !includeOutboundField(key, inData, outbound) {
			continue
		}
		outbound[key] = value
	}
	return nil
}

func outboundAtAddress(outbound, addr map[string]interface{}) map[string]interface{} {
	// Copy original config
	newOut := make(map[string]interface{}, len(outbound))
	for key, value := range outbound {
		newOut[key] = value
	}
	// Change and push copied config
	server, _ := addr["server"].(string)
	newOut["server"] = util.NormalizeHost(server)
	port, _ := addr["server_port"].(float64)
	newOut["server_port"] = int(port)

	// Override TLS
	if addrTls, ok := addr["tls"].(map[string]interface{}); ok {
		// Copy the inbound's TLS too: every address shares that map,
		// so writing into it would give all of them the last
		// address's server_name.
		inTls, _ := newOut["tls"].(map[string]interface{})
		outTls := make(map[string]interface{}, len(inTls)+len(addrTls))
		for key, value := range inTls {
			outTls[key] = value
		}
		for key, value := range addrTls {
			outTls[key] = value
		}
		newOut["tls"] = outTls
	}
	return newOut
}

// Give each consumer the original display label before it resolves collisions.
func expandOutboundAddresses(inData *model.Inbound, outbound map[string]interface{}, clientRemark string,
	push func(*model.Inbound, map[string]any, string),
) error {
	var addrs []map[string]interface{}
	err := json.Unmarshal(inData.Addrs, &addrs)
	if err != nil {
		return err
	}
	tag, _ := outbound["tag"].(string)
	// A realm client finds the server through the realm, so the inbound's
	// addresses have nothing to override.
	_, viaRealm := outbound["realm"]
	if len(addrs) == 0 || viaRealm {
		applyDefaultHost(outbound)
		push(inData, outbound, util.JoinRemark(clientRemark, tag))
	} else {
		for _, addr := range addrs {
			newOut := outboundAtAddress(outbound, addr)
			applyDefaultHost(newOut)

			remark, _ := addr["remark"].(string)
			push(inData, newOut, util.JoinRemark(clientRemark, tag+remark))
		}
	}
	return nil
}

func applyShadowsocksOutbound(inData *model.Inbound, configs, outbound map[string]interface{}) error {
	var userPass []string
	var inbOptions map[string]interface{}
	err := json.Unmarshal(inData.Options, &inbOptions)
	if err != nil {
		return err
	}
	method, _ := inbOptions["method"].(string)
	if strings.HasPrefix(method, "2022") {
		inbPass, _ := inbOptions["password"].(string)
		userPass = append(userPass, inbPass)
	}
	// Two assertions chained: when the first fails it yields a nil
	// map, and indexing that is fine, but the shape is worth reading
	// in one step rather than trusting the chain.
	var pass string
	if cfg, ok := configs[util.ShadowsocksClientConfigKey(method)].(map[string]interface{}); ok {
		pass, _ = cfg["password"].(string)
	}
	userPass = append(userPass, pass)
	outbound["password"] = strings.Join(userPass, ":")
	return nil
}

func includeOutboundField(key string, inbound *model.Inbound, outbound map[string]interface{}) bool {
	if key == "name" || key == "alterId" {
		return false
	}
	if key != "flow" {
		return true
	}
	if inbound.TlsId == 0 {
		return false
	}
	if transport, ok := outbound["transport"].(map[string]interface{}); ok {
		if kind, _ := transport["type"].(string); kind != "" {
			return false
		}
	}
	return true
}
