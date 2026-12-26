// Package personalwg imports one client-owned WireGuard profile for
// Shadowrocket. It never reads panel endpoints or creates a peer.
package personalwg

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxConfigBytes   = 64 * 1024
	wgAllowedIPs     = "allowed-ips"
	interfaceSection = "[interface]"
	peerSection      = "[peer]"
)

// These messages cross the API boundary. Never include a line, key or
// rejected value, including in an error for an unrecognized directive.
var (
	errName           = errors.New("wgName")
	errFile           = errors.New("wgFile")
	errSections       = errors.New("wgSections")
	errUnsupported    = errors.New("wgUnsupported")
	errDuplicate      = errors.New("wgDuplicate")
	errEmpty          = errors.New("wgEmpty")
	errCredentials    = errors.New("wgCredentials")
	errEndpoint       = errors.New("wgEndpoint")
	errNetwork        = errors.New("wgNetwork")
	errOptions        = errors.New("wgOptions")
	errAWG            = errors.New("wgAWG")
	errUnsupportedAWG = errors.New("wgUnsupportedAWG")

	keyInName = regexp.MustCompile(`[a-zA-Z0-9+/]{43}=`)
	dnsLabel  = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
)

func validName(s string) bool {
	unsafe := func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
	}
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 128 &&
		!keyInName.MatchString(s) && strings.IndexFunc(s, unsafe) < 0
}

// Parse accepts a single Interface followed by a single Peer. The result
// contains credentials and is for the owner's private subscription only.
func Parse(name, raw string) (map[string]any, error) {
	name = strings.TrimSpace(name)
	if !validName(name) {
		return nil, errName
	}
	q, awg, err := readINI(raw)
	if err != nil {
		return nil, err
	}
	host, port, ok := endpoint(q.Get("endpoint"))
	if !ok {
		return nil, errEndpoint
	}
	p, err := project(name, host, port, q.Get("privatekey"), q)
	if err != nil {
		return nil, err
	}
	if err = checkPersonal(p); err != nil {
		return nil, err
	}
	if len(awg) > 0 {
		options, err := awgOptions(awg)
		if err != nil {
			return nil, err
		}
		p["amnezia-wg-option"] = options
	}
	return p, nil
}

var interfaceFields = map[string]string{
	"privatekey": "privatekey", "address": "address", "dns": "dns", "mtu": "mtu",
	"udp": "udp", "remotednsresolve": "remote-dns-resolve", "reserved": "reserved",
}
var peerFields = map[string]string{
	"publickey": "publickey", "endpoint": "endpoint", "allowedips": wgAllowedIPs,
	"presharedkey": wgPreSharedKey, "persistentkeepalive": "persistent-keepalive", "reserved": "reserved",
}

func readINI(raw string) (url.Values, map[string]string, error) {
	if len(raw) > MaxConfigBytes || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return nil, nil, errFile
	}
	raw = strings.ReplaceAll(strings.TrimPrefix(raw, "\ufeff"), "\r\n", "\n")
	if strings.ContainsRune(raw, '\r') {
		return nil, nil, errFile
	}
	q := url.Values{}
	awg := map[string]string{}
	section := ""
	for line := range strings.SplitSeq(raw, "\n") {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		next, err := parseINILine(q, awg, section, line)
		if err != nil {
			return nil, nil, err
		}
		section = next
	}
	if section != peerSection {
		return nil, nil, errSections
	}
	return q, awg, nil
}

func parseINILine(q url.Values, awg map[string]string, section, line string) (string, error) {
	if strings.HasPrefix(line, "[") {
		next := strings.ToLower(line)
		open := next == interfaceSection && section == ""
		peer := next == peerSection && section == interfaceSection
		if !open && !peer {
			return "", errSections
		}
		return next, nil
	}
	if section == "" {
		return "", errSections
	}
	key, value, ok := strings.Cut(line, "=")
	if !ok {
		return "", errFile
	}
	key = strings.ToLower(strings.TrimSpace(key))
	return section, setField(q, awg, section == peerSection, key, strings.TrimSpace(value))
}

func setField(q url.Values, awg map[string]string, peer bool, key, value string) error {
	fields := interfaceFields
	if peer {
		fields = peerFields
	}
	k, ok := fields[key]
	if !ok && (peer || awgFields[key] == "") {
		if unsupportedAWG.MatchString(key) {
			return errUnsupportedAWG
		}
		return errUnsupported
	}
	if value == "" {
		return errEmpty
	}
	if q.Has(k) || awg[key] != "" {
		return errDuplicate
	}
	if !ok {
		awg[key] = value
		return nil
	}
	switch k {
	case "address", "dns", wgAllowedIPs, "reserved":
		parts := strings.Split(value, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		value = strings.Join(parts, ",")
	case "persistent-keepalive":
		if strings.EqualFold(value, "off") {
			value = "0"
		}
	}
	q.Set(k, value)
	return nil
}

func endpoint(value string) (string, int, bool) {
	host, port, err := net.SplitHostPort(value)
	n, e := strconv.ParseUint(port, 10, 16)
	if err != nil || e != nil || n == 0 {
		return "", 0, false
	}
	bracketed := strings.HasPrefix(value, "[")
	if addr, err := netip.ParseAddr(host); err == nil {
		return host, int(n), addr.Is6() == bracketed && usable(addr)
	}
	domain := strings.TrimSuffix(host, ".")
	if bracketed || len(domain) > 253 || strings.Trim(domain, "0123456789.") == "" {
		return "", 0, false
	}
	for part := range strings.SplitSeq(domain, ".") {
		if !dnsLabel.MatchString(part) {
			return "", 0, false
		}
	}
	return host, int(n), true
}

func usable(a netip.Addr) bool {
	return a.IsValid() && !a.IsUnspecified() && !a.IsMulticast() && !a.Is4In6() && a.Zone() == ""
}

// The existing link dialect predates these checks. Do not silently add an
// address family, route, resolver or implicit default route to a new import.
func checkPersonal(p map[string]any) error {
	if mtu, ok := p["mtu"].(uint64); ok && (mtu > 9000 || p["ipv6"] != nil && mtu < 1280) {
		return errOptions
	}
	families := map[int]bool{}
	for _, k := range []string{"ip", "ipv6"} {
		if address, present := p[k].(string); present {
			addr, _ := netip.ParseAddr(address)
			if !usable(addr) {
				return errNetwork
			}
			families[addr.BitLen()] = true
		}
	}
	routes, _ := p[wgAllowedIPs].([]string)
	dns, _ := p["dns"].([]string)
	if len(routes) == 0 || p["remote-dns-resolve"] == true && len(dns) == 0 {
		return errNetwork
	}
	if err := checkRoutes(routes, families); err != nil {
		return err
	}
	return checkDNS(dns, families)
}

func checkDNS(dns []string, families map[int]bool) error {
	seen := map[netip.Addr]bool{}
	for _, value := range dns {
		addr, _ := netip.ParseAddr(value)
		if !families[addr.BitLen()] || !usable(addr) {
			return errNetwork
		}
		if seen[addr] {
			return errDuplicate
		}
		seen[addr] = true
	}
	return nil
}

func checkRoutes(routes []string, families map[int]bool) error {
	seen := map[netip.Prefix]bool{}
	for _, value := range routes {
		prefix, _ := netip.ParsePrefix(value)
		addr := prefix.Addr()
		if !families[addr.BitLen()] || addr.Is4In6() || prefix != prefix.Masked() {
			return errNetwork
		}
		if seen[prefix] {
			return errDuplicate
		}
		seen[prefix] = true
	}
	return nil
}
