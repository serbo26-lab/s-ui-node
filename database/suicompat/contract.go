package suicompat

import (
	"encoding/json"
	"reflect"
	"strings"
)

func Models() []any {
	return []any{&Setting{}, &Tls{}, &Inbound{}, &Outbound{}, &Service{}, &Endpoint{}, &User{}, &Tokens{}, &Stats{}, &Client{}, &Changes{}}
}

func SettingSupported(key string) bool {
	switch key {
	case "version", "secret", "config", "maintenance", "webListen", "webDomain", "webPort", "webCertFile", "webKeyFile", "webPath", "webURI",
		"sessionMaxAge", "trafficAge", "statsBucketSeconds", "timeLocation", "subListen", "subPort", "subPath", "subDomain", "subCertFile", "subKeyFile",
		"subUpdates", "subEncode", "subShowInfo", "subRemarkPrefix", "subURI", "subJsonExt", "subClashExt", "subCustomHeaders", "subClashNoDefGrp",
		"subClashSprtAll", "subClashUdp", "globalReset", "globalResetLast":
		return true
	}
	return false
}

func ClientProtocolSupported(protocol string) bool {
	switch protocol {
	case "socks", "http", "mixed", "shadowsocks", "shadowsocks16", "vmess", "vless", "trojan", "hysteria", "hysteria2", "tuic", "shadowtls", "anytls", "snell", "naive":
		return true
	}
	return false
}

// Changes are historical request bodies, so a supported table name alone does
// not make them safe to export. Only known stock bodies are retained.
func Change(key string, raw json.RawMessage) (json.RawMessage, bool) {
	if key == "clients" {
		var value any
		if json.Unmarshal(raw, &value) != nil {
			return nil, false
		}
		return cleanClientChange(value)
	}
	switch key {
	case "inbounds", "outbounds", "endpoints", "services", "tls", "config", "settings", "users", "tokens":
		var value any
		if json.Unmarshal(raw, &value) != nil || extensionInChange(value) {
			return nil, false
		}
		if key == "settings" {
			if settings, ok := value.(map[string]any); ok {
				for name := range settings {
					if !SettingSupported(name) {
						return nil, false
					}
				}
			}
		}
		return raw, true
	default:
		return nil, false
	}
}

func extensionInChange(value any) bool {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			if strings.HasPrefix(key, "node_") || strings.HasPrefix(key, "ip_control") || key == "nodes" || key == "nodeinbounds" || key == "direct_nodes" || key == "group_nodes" || extensionInChange(item) {
				return true
			}
		}
	case []any:
		for _, item := range typed {
			if extensionInChange(item) {
				return true
			}
		}
	}
	return false
}

func cleanClientChange(value any) (json.RawMessage, bool) {
	switch typed := value.(type) {
	case map[string]any:
		allowed := map[string]bool{}
		typeOf := reflect.TypeFor[Client]()
		for i := 0; i < typeOf.NumField(); i++ {
			allowed[strings.Split(typeOf.Field(i).Tag.Get("json"), ",")[0]] = true
		}
		for key := range typed {
			if !allowed[key] {
				delete(typed, key)
			}
		}
		if credentials, ok := typed["config"].(map[string]any); ok {
			for protocol := range credentials {
				if !ClientProtocolSupported(protocol) {
					delete(credentials, protocol)
				}
			}
		}
	case []any:
		for index, item := range typed {
			cleaned, ok := cleanClientChange(item)
			if !ok || json.Unmarshal(cleaned, &typed[index]) != nil {
				return nil, false
			}
		}
	case string, float64, nil:
	default:
		return nil, false
	}
	body, err := json.Marshal(value)
	return body, err == nil
}
