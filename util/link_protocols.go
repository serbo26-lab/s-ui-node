package util

func mixedLink(config map[string]map[string]interface{}, addrs []map[string]interface{}) []string {
	if mixed := config["mixed"]; len(mixed) != 0 {
		return append(socksLink(mixed, addrs), httpLink(mixed, addrs)...)
	}
	return append(socksLink(config["socks"], addrs), httpLink(config["http"], addrs)...)
}

func hysteria2ShareLink(config, inbound map[string]interface{}, addrs []map[string]interface{}) []string {
	if _, viaRealm := inbound["realm"].(map[string]interface{}); viaRealm {
		return nil
	}
	return hysteria2Link(config, inbound, addrs)
}
