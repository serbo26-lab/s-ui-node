package sub

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// Keep the operator's working tunnel intact. These options need verification
// on the receiving app and are never copied into the separate rules file.
func srExperimentalWarp(p map[string]any) bool {
	options, _ := p["amnezia-wg-option"].(map[string]any)
	return options["version"] != nil || p["refresh-server-ip-interval"] != nil
}

const srWGPreSharedKey = "pre-shared-key"

// Only a client-assigned external peer can supply an ordinary WG profile.
// A server-side endpoint or the panel's own key store is never inspected.
func (l *shadowrocketList) externalWireGuard(u *url.URL, source string) {
	q, err := url.ParseQuery(u.RawQuery)
	port, _ := strconv.Atoi(u.Port())
	_, hasPassword := u.User.Password()
	if err != nil || hasPassword || !srValidHost(u.Hostname()) || u.Path != "" || !srPort(port) {
		l.reject(source, "address")
		return
	}
	for key, values := range q {
		switch key {
		case "publickey", "address", "mtu", "dns", "reserved", "udp", "allowed-ips", "persistent-keepalive", "remote-dns-resolve", srWGPreSharedKey:
		default:
			l.reject(source, "wgExtension")
			return
		}
		if len(values) != 1 || values[0] == "" {
			l.reject(source, "invalid")
			return
		}
	}
	p := map[string]any{"name": u.Fragment, "type": "wireguard", "server": u.Hostname(), "port": port}
	keys := map[string]string{"private-key": u.User.Username(), "public-key": q.Get("publickey")}
	if q.Has(srWGPreSharedKey) {
		keys[srWGPreSharedKey] = q.Get(srWGPreSharedKey)
	}
	for key, value := range keys {
		k, e := wgtypes.ParseKey(value)
		if e != nil || k == (wgtypes.Key{}) {
			l.reject(source, "credentials")
			return
		}
		p[key] = value
	}
	if !srWGNetworks(p, q) || !srWGOptions(p, q) {
		l.reject(source, "wgOptions")
		return
	}
	l.direct(p, source)
}

func srWGNetworks(p map[string]any, q url.Values) bool {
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
	return srWGLists(p, q)
}

func srWGLists(p map[string]any, q url.Values) bool {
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

func srWGOptions(p map[string]any, q url.Values) bool {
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
	return srWGReserved(p, q.Get("reserved"))
}

func srWGReserved(p map[string]any, value string) bool {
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
