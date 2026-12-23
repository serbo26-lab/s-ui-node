package sub

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/util"
	"github.com/gofrs/uuid/v5"
)

const srDialerProxy = "dialer-proxy"

func srValidHost(host string) bool {
	if ip, err := netip.ParseAddr(util.NormalizeHost(host)); err == nil {
		return !ip.IsUnspecified() && ip.Zone() == ""
	}
	return host != "" && !strings.ContainsAny(host, "[]:%\\ \t\r\n/@?#")
}

func srValidPortRange(part string) bool {
	a, b, pair := strings.Cut(strings.ReplaceAll(part, "-", ":"), ":")
	if !srPort(a) {
		return false
	}
	if !pair {
		return true
	}
	lo, _ := strconv.Atoi(a)
	hi, err := strconv.Atoi(b)
	return err == nil && hi >= lo && hi <= 65535
}

func srValidPorts(value any) bool {
	if value == nil {
		return true
	}
	ports, ok := value.([]any)
	if !ok || len(ports) == 0 {
		return false
	}
	for _, v := range ports {
		s, ok := v.(string)
		if !ok || !srValidPortRange(s) {
			return false
		}
	}
	return true
}

func srCredentials(ob map[string]any) string {
	var required []string
	switch ob["type"] {
	case "vmess", "vless", "tuic":
		if id, err := uuid.FromString(srString(ob, "uuid")); err != nil || id == uuid.Nil {
			return "credentials.uuid"
		}
		if ob["type"] == "tuic" {
			required = []string{"password"}
		}
	case "hysteria2", "trojan", "anytls":
		required = []string{"password"}
	case "shadowsocks":
		required = []string{"method", "password"}
	case "snell":
		required = []string{"psk"}
	case "hysteria":
		required = []string{"auth_str"}
	case "socks", "http":
		if (srString(ob, "username") == "") != (srString(ob, "password") == "") {
			return "credentials"
		}
	default:
		return "protocol"
	}
	for _, k := range required {
		if strings.TrimSpace(srString(ob, k)) == "" {
			return "credentials." + k
		}
	}
	return ""
}

// Inspect raw members before an override or the shared link converter can
// erase an option. Keep numeric tokens exact until the VMess range checks.
func srReadObject(data []byte) map[string]any {
	return srDecodeObject(data, true)
}

func srDecodeObject(data []byte, preserveNumbers bool) map[string]any {
	if !json.Valid(data) {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if preserveNumbers {
		decoder.UseNumber()
	}
	if first, err := decoder.Token(); err != nil || first != json.Delim('{') {
		return nil
	}
	fields := make(map[string]any)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil
		}
		var value any
		if decoder.Decode(&value) != nil {
			return nil
		}
		// Only normalize top-level routing and protocol selectors. A later
		// spelling must not hide an earlier, incompatible choice.
		switch name := strings.ToLower(strings.ReplaceAll(key, "_", "-")); name {
		case "chain", "underlying-proxy", "proxy-pass", srDialerProxy, "detour", "security", "scy", "version":
			if _, duplicate := fields[name]; duplicate {
				return nil
			}
			key = name
		}
		fields[key] = value
	}
	if !nestsWithin(fields, maxOutboundDepth) {
		return nil
	}
	return fields
}

// detour and dialer-proxy retain their format-specific checks. In particular
// even an empty string is unsupported for those two options in VMess links.
func srDependencyIssue(fields map[string]any) string {
	for _, key := range []string{"chain", "underlying-proxy", "proxy-pass"} {
		if value, present := fields[key]; present && value != "" {
			return srUnsupportedPrefix + key
		}
	}
	for _, key := range []string{srDialerProxy, "detour"} {
		if fields[key] != nil && fields[key] != "" {
			return srUnsupportedPrefix + key
		}
	}
	return ""
}

// The shared Clash converter assumes automatic VMess security and SOCKS5.
// Accept only choices the Shadowrocket projection can represent exactly.
func srProtocolIssue(ob map[string]any) string {
	switch ob["type"] {
	case "vmess":
		if v, present := ob["security"]; present {
			switch v {
			case "", "auto", "none", "aes-128-gcm", "chacha20-poly1305":
			default:
				return "unsupported.security"
			}
		}
	case "socks":
		if v, present := ob["version"]; present && v != "" && v != "5" && v != float64(5) {
			return "unsupported.version"
		}
	}
	return ""
}

func srVMessNumbers(fields map[string]any, aidKey, portKey string) string {
	if value, present := fields[aidKey]; present {
		aid, err := strconv.ParseUint(fmt.Sprint(value), 10, 16)
		if err != nil {
			return "invalid." + aidKey
		}
		fields[aidKey] = aid
	}
	port, err := strconv.ParseUint(fmt.Sprint(fields[portKey]), 10, 16)
	if err != nil || port == 0 {
		return "invalid." + portKey
	}
	fields[portKey] = port
	return ""
}

// The shared link reader expects a numeric aid and reads only the URL host.
// Normalize just this projection, including standard Base64 containing a slash.
func srVMessLink(encoded string) (string, string) {
	data, err := util.B64StrToByte(encoded)
	if err != nil {
		return "", "invalid"
	}
	fields := srReadObject(data)
	if fields == nil {
		return "", "invalid"
	}
	if why := srVMessIssue(fields); why != "" {
		return "", why
	}
	if why := srDependencyIssue(fields); why != "" {
		return "", why
	}
	normalized, err := json.Marshal(fields)
	if err != nil {
		return "", "invalid"
	}
	return "vmess://" + base64.RawURLEncoding.EncodeToString(normalized), ""
}

func srVMessIssue(fields map[string]any) string {
	switch strings.ToLower(srString(fields, "net")) {
	case "", "tcp", "ws", "http", "h2", "grpc":
	default:
		return "transport"
	}
	switch srString(fields, "tls") {
	case "", "none", "tls":
	default:
		return "tls"
	}
	for _, k := range []string{"allowInsecure", "insecure", "pbk", "pinSHA256", "ech", "detour", srDialerProxy} {
		if fields[k] != nil {
			return srUnsupportedPrefix + k
		}
	}
	// The link parser retains only the automatic cipher. Do not lose an
	// explicit choice while normalizing a Base64 link.
	for _, key := range []string{"scy", "security"} {
		if v, present := fields[key]; present && v != "" && v != "auto" {
			return srUnsupportedPrefix + key
		}
	}
	return srVMessNumbers(fields, "aid", "port")
}

func srQueryIssue(q url.Values) string {
	for k, v := range q {
		if len(v) != 1 {
			return "invalid"
		}
		switch k {
		case "type", "host", "path", "headerType", "serviceName", "security", "fp", "sni", "allowInsecure", "insecure", "alpn", "disable_sni", "pbk", "sid", "flow", "encryption", "udp", "packetEncoding", "packet_encoding",
			"obfs", "obfs-password", "obfs-min-packet-size", "obfs-max-packet-size", "upmbps", "downmbps", "mport", "fastopen", "hop-interval", "bbr-profile", "congestion_control", "udp_relay_mode", "auth", "obfsParam":
		case "keepalive", "detour", srDialerProxy, "proxy", "plugin", "obfs-local", "awg", "amnezia-wg-option", "pinSHA256", "pin-sha256", "ech", "spx", "mode", "extra", "allowInsecureCert":
			return srUnsupportedPrefix + k
		default:
			// An arbitrary query key could itself contain a secret.
			return "unsupported.query"
		}
	}
	switch q.Get("type") {
	case "", "ws", "httpupgrade", "grpc", "tcp", "http", "h2":
	default:
		return "transport"
	}
	switch q.Get("security") {
	case "", "none", "tls", "reality":
	default:
		return "tls"
	}
	if o := q.Get("obfs"); o != "" && o != "salamander" && o != "gecko" {
		return "obfs"
	}
	if q.Has("allowInsecure") && q.Has("insecure") && q.Get("allowInsecure") != q.Get("insecure") {
		return "tls"
	}
	return ""
}

func srBooleanOptions(ob map[string]any, q url.Values) string {
	for _, key := range []string{"udp", "fastopen", "insecure", "allowInsecure", "disable_sni"} {
		if !q.Has(key) {
			continue
		}
		v := q.Get(key)
		if v != "1" && v != "0" && v != "true" && v != "false" {
			return "invalid"
		}
		flag, _ := strconv.ParseBool(v)
		switch key {
		case "udp", "fastopen":
			ob[key] = flag
		case "insecure", "allowInsecure":
			tls, _ := ob["tls"].(map[string]any)
			if !asBool(tls["enabled"]) {
				return "tls"
			}
			tls["insecure"] = flag
		}
	}
	return ""
}

func srLinkOptions(ob map[string]any, q url.Values) string {
	if why := srBooleanOptions(ob, q); why != "" {
		return why
	}
	if q.Has("packetEncoding") && q.Has("packet_encoding") {
		return "invalid"
	}
	for _, name := range []string{"packetEncoding", "packet_encoding"} {
		if value := q.Get(name); value != "" {
			if ob["type"] != "vless" || (value != "xudp" && value != "packetaddr") {
				return "unsupported.packet_encoding"
			}
			ob["packet_encoding"] = value
		}
	}
	if interval := q.Get("hop-interval"); interval != "" {
		if _, e := strconv.Atoi(interval); e == nil {
			interval += "s"
		}
		ob["hop_interval"] = interval
	}
	return ""
}
