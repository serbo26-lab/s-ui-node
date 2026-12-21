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

// Keep JSON number tokens intact until range and integer checks are complete.
func srReadObject(data []byte) map[string]any {
	var fields map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if !json.Valid(data) || decoder.Decode(&fields) != nil {
		return nil
	}
	return fields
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
	for _, k := range []string{"allowInsecure", "insecure", "pbk", "pinSHA256", "ech", "detour", "dialer-proxy"} {
		if fields[k] != nil {
			return srUnsupportedPrefix + k
		}
	}
	if cipher := srString(fields, "scy"); cipher != "" && cipher != "auto" {
		return "unsupported.scy"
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
		case "keepalive", "detour", "dialer-proxy", "proxy", "plugin", "obfs-local", "awg", "amnezia-wg-option", "pinSHA256", "pin-sha256", "ech", "spx", "mode", "extra", "allowInsecureCert":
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
