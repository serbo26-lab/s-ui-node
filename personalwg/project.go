package personalwg

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

const wgPreSharedKey = "pre-shared-key"

// FromLink preserves the established wireguard:// subscription dialect.
// In particular, do not accept INI-only extensions through untrusted links.
func FromLink(u *url.URL, port int) (map[string]any, string) {
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, "address"
	}
	for key, values := range q {
		switch key {
		case "publickey", "address", "mtu", "dns", "reserved", "udp", "allowed-ips", "persistent-keepalive", "remote-dns-resolve", wgPreSharedKey:
		default:
			return nil, "wgExtension"
		}
		if len(values) != 1 || values[0] == "" {
			return nil, "invalid"
		}
	}
	p, err := project(u.Fragment, u.Hostname(), port, u.User.Username(), q)
	if err == errCredentials {
		return nil, "credentials"
	}
	if err != nil {
		return nil, "wgOptions"
	}
	return p, ""
}

// Both imports use the same key roles, host addresses and YAML option names.
func project(name, server string, port int, private string, q url.Values) (map[string]any, error) {
	p := map[string]any{"name": name, "type": "wireguard", "server": server, "port": port}
	keys := map[string]string{"private-key": private, "public-key": q.Get("publickey")}
	if q.Has(wgPreSharedKey) {
		keys[wgPreSharedKey] = q.Get(wgPreSharedKey)
	}
	for key, value := range keys {
		k, e := wgtypes.ParseKey(value)
		if e != nil || k == (wgtypes.Key{}) {
			return nil, errCredentials
		}
		p[key] = value
	}
	if !wgNetworks(p, q) {
		return nil, errNetwork
	}
	if !wgOptions(p, q) {
		return nil, errOptions
	}
	return p, nil
}

func wgNetworks(p map[string]any, q url.Values) bool {
	for _, part := range strings.Split(q.Get("address"), ",") {
		addr, err := netip.ParsePrefix(part)
		if err != nil || addr.Bits() != addr.Addr().BitLen() {
			return false
		}
		key := "ip"
		if addr.Addr().Is6() {
			key = "ipv6"
		}
		if p[key] != nil {
			return false
		}
		p[key] = addr.Addr().String()
	}
	return wgLists(p, q)
}

func wgLists(p map[string]any, q url.Values) bool {
	for _, key := range []string{"dns", "allowed-ips"} {
		if !q.Has(key) {
			continue
		}
		values := strings.Split(q.Get(key), ",")
		for _, v := range values {
			if key == "dns" {
				if _, e := netip.ParseAddr(v); e != nil {
					return false
				}
			} else if _, e := netip.ParsePrefix(v); e != nil {
				return false
			}
		}
		p[key] = values
	}
	return true
}

func wgOptions(p map[string]any, q url.Values) bool {
	for _, key := range []string{"udp", "remote-dns-resolve"} {
		if q.Has(key) {
			b, e := strconv.ParseBool(q.Get(key))
			if e != nil {
				return false
			}
			p[key] = b
		}
	}
	for _, key := range []string{"mtu", "persistent-keepalive"} {
		if q.Has(key) {
			v, e := strconv.ParseUint(q.Get(key), 10, 16)
			if e != nil || (key == "mtu" && v < 576) {
				return false
			}
			p[key] = v
		}
	}
	if !q.Has("reserved") {
		return true
	}
	return wgReserved(p, q.Get("reserved"))
}

func wgReserved(p map[string]any, value string) bool {
	var reserved []int
	for _, v := range strings.Split(value, ",") {
		n, e := strconv.ParseUint(v, 10, 8)
		if e != nil {
			return false
		}
		reserved = append(reserved, int(n))
	}
	if len(reserved) != 3 {
		return false
	}
	p["reserved"] = reserved
	return true
}
