package sub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/database/model"
)

// The shared converter merges maps. Check routing choices before an override
// can erase a restriction, then check every expanded address in stageChain.
func srOriginalChainIssue(in *model.Inbound, client *model.Client, fields map[string]any) string {
	if in.Type != "vless" || fields["type"] != "vless" {
		return "chain.protocol"
	}
	if !srChainKeys(in.OutJson, false) || !srChainKeys(client.Config, true) {
		return "invalid"
	}
	if why := srTLSIssue(fields); why != "" {
		return why
	}
	if why := srTransportIssue(fields); why != "" {
		return why
	}
	return srChainIssue(fields)
}

// Check the original JSON before decoding duplicate members into a map.
// Inspect only the VLESS portion of a client's multi-protocol config.
func srChainKeys(data []byte, config bool) bool {
	if config && bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return true
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		var raw json.RawMessage
		if err != nil || !ok || d.Decode(&raw) != nil {
			return false
		}
		if config && key != "vless" {
			continue
		}
		if seen[key] {
			return false
		}
		seen[key] = true
		if !srNestedChainKeys(key, raw, config) {
			return false
		}
	}
	return true
}

// Inspect the VLESS config and nested routing objects before decoding
// them into maps could lose a duplicate option.
func srNestedChainKeys(key string, raw json.RawMessage, config bool) bool {
	if config {
		return srChainKeys(raw, false)
	}
	switch key {
	case "tls", "transport", "headers", "multiplex":
		if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
			return srChainKeys(raw, false)
		}
	}
	return true
}

func srChainWebSocket(ws map[string]any) bool {
	for _, field := range []string{"path", "host", "early_data_header_name"} {
		if v, ok := ws[field]; ok {
			if _, text := v.(string); !text {
				return false
			}
		}
	}
	if v, ok := ws["max_early_data"]; ok {
		switch v.(type) {
		case json.Number, float64:
		default:
			return false
		}
		if _, err := strconv.ParseUint(fmt.Sprint(v), 10, 32); err != nil {
			return false
		}
	}
	if raw, ok := ws["headers"]; ok {
		h, valid := raw.(map[string]any)
		return valid && srChainHeaders(h, srString(ws, "host"))
	}
	return true
}

func srChainHeaders(headers map[string]any, host string) bool {
	seen := map[string]bool{}
	for name, value := range headers {
		key := strings.ToLower(name)
		if seen[key] {
			return false
		}
		seen[key] = true
		if values, ok := value.([]any); ok {
			if len(values) != 1 {
				return false
			}
			value = values[0]
		}
		text, ok := value.(string)
		if !ok || (key == "host" && host != "" && text != host) {
			return false
		}
	}
	return true
}
