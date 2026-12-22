package sub

import (
	"net/url"
	"time"

	"github.com/alireza0/s-ui/util"
)

func applyClashRealm(proxy, outbound, realm map[string]interface{}) bool {
	raw, _ := realm["server_url"].(string)
	realmURL, err := url.Parse(raw)
	id, _ := realm["realm_id"].(string)
	if err != nil || realmURL.Hostname() == "" || id == "" || outbound["type"] != "hysteria2" {
		return false
	}
	opts := map[string]interface{}{"enable": true, "server-url": raw, "realm-id": id}
	if servers, ok := realm["stun_servers"]; ok {
		opts["stun-servers"] = servers
	}
	if token, ok := realm["token"].(string); ok && token != "" {
		opts["token"] = token
	}
	proxy["realm-opts"] = opts
	server, _ := outbound["server"].(string)
	if server == "" {
		proxy["server"] = clashRealmServer(outbound, realmURL.Hostname())
	}
	if proxy["port"] == nil {
		proxy["port"] = 443
	}
	return true
}

func clashRealmServer(outbound map[string]interface{}, hostname string) string {
	if tls, ok := outbound["tls"].(map[string]interface{}); ok {
		if name, ok := tls["server_name"].(string); ok && name != "" {
			return name
		}
	}
	return hostname
}

func applyClashTUICOptions(proxy, outbound map[string]interface{}) {
	if reduceRTT, ok := outbound["zero_rtt_handshake"].(bool); ok {
		proxy["reduce-rtt"] = reduceRTT
	}
	if heartbeat, ok := outbound["heartbeat"].(string); ok {
		if interval, err := time.ParseDuration(heartbeat); err == nil && interval.Milliseconds() > 0 {
			proxy["heartbeat-interval"] = interval.Milliseconds()
		}
	}
	if relay, ok := outbound["udp_relay_mode"].(string); ok && relay != "" {
		proxy["udp-relay-mode"] = relay
	}
}

func applyClashHysteria2Options(proxy, outbound map[string]interface{}) {
	proxy["password"] = scalar(outbound["password"])
	if profile, ok := outbound["bbr_profile"].(string); ok && profile != "" {
		proxy["bbr-profile"] = profile
	}
	obfs, ok := outbound["obfs"].(map[string]interface{})
	if !ok {
		return
	}
	proxy["obfs"] = scalar(obfs["type"])
	proxy["obfs-password"] = scalar(obfs["password"])
	for _, bound := range []string{"min", "max"} {
		// URI imports supply integers, JSON configurations supply float64.
		var size int
		switch value := obfs[bound+"_packet_size"].(type) {
		case int:
			size = value
		case float64:
			size = int(value)
		}
		if size > 0 {
			proxy["obfs-"+bound+"-packet-size"] = size
		}
	}
}

func applyClashHopInterval(proxy, outbound map[string]interface{}) {
	if interval, ok := outbound["hop_interval"].(string); ok {
		if hop, err := time.ParseDuration(interval); err == nil && hop >= time.Second {
			proxy["hop-interval"] = int64(hop / time.Second)
		}
	}
}

func applyClashSnellOptions(proxy, outbound map[string]interface{}) {
	proxy["psk"], proxy["version"] = scalar(outbound["psk"]), scalar(outbound["version"])
	if version, _ := outbound["version"].(float64); version == 6 {
		proxy["userkey"] = scalar(outbound["userkey"])
	}
	for _, key := range []string{"mode", "reuse"} {
		if value, ok := outbound[key]; ok {
			proxy[key] = value
		}
	}
	if mode, ok := outbound["obfs_mode"].(string); ok && mode != "" {
		obfs := map[string]interface{}{"mode": mode}
		if host, ok := outbound["obfs_host"].(string); ok && host != "" {
			obfs["host"] = host
		}
		proxy["obfs-opts"] = obfs
	}
}

func applyClashPacketEncoding(proxy, outbound map[string]interface{}) {
	if proxy["type"] == "vless" {
		if encoding, ok := outbound["packet_encoding"].(string); ok && encoding != "" {
			proxy["packet-encoding"] = encoding
		}
	}
}

func clashHTTPTransportOptions(transport map[string]interface{}, isTLS bool) (string, map[string]interface{}) {
	opts := make(map[string]interface{})
	if path, ok := transport["path"].([]interface{}); ok && len(path) > 0 {
		opts["path"] = scalar(path[0])
	} else if path, ok := transport["path"].(string); ok {
		opts["path"] = path
	}
	hosts := util.HTTPTransportHosts(transport["host"])
	if isTLS {
		if len(hosts) > 0 {
			opts["host"] = hosts
		}
		return "h2", opts
	}
	httpOpts := map[string]interface{}{}
	if path, ok := opts["path"].(string); ok && path != "" {
		httpOpts["path"] = []string{path}
	}
	if len(hosts) > 0 {
		httpOpts["headers"] = map[string][]string{"Host": hosts}
	}
	return "http", httpOpts
}
