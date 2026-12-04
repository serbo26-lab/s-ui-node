package nodewebsite

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
)

// RealityAuthKeys describes the exact authentication sets used by the pinned
// native TLS handler. Short IDs are decoded and padded to eight bytes there.
// Only hashes leave this helper; private keys never become plan identifiers.
func RealityAuthKeys(in map[string]any) ([]string, error) {
	tls, _ := in["tls"].(map[string]any)
	reality, _ := tls["reality"].(map[string]any)
	key, _ := reality["private_key"].(string)
	decoded, err := base64.RawURLEncoding.DecodeString(key)
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("node_website_shared_invalid")
	}
	decoded[0] &= 248
	decoded[31] = decoded[31]&127 | 64
	ids, err := realityShortIDs(reality["short_id"])
	if err != nil {
		return nil, err
	}
	result := make([]string, 0, len(ids))
	for _, id := range ids {
		var identity [40]byte
		copy(identity[:32], decoded)
		if len(id) > 16 {
			return nil, errors.New("node_website_shared_invalid")
		}
		if _, err := hex.Decode(identity[32:], []byte(id)); err != nil {
			return nil, errors.New("node_website_shared_invalid")
		}
		digest := sha256.Sum256(identity[:])
		result = append(result, hex.EncodeToString(digest[:]))
	}
	return result, nil
}

func realityShortIDs(raw any) ([]string, error) {
	switch value := raw.(type) {
	case nil:
		return []string{""}, nil
	case string:
		return []string{value}, nil
	case []string:
		if len(value) == 0 {
			return []string{""}, nil
		}
		return value, nil
	case []any:
		if len(value) == 0 {
			return []string{""}, nil
		}
		result := make([]string, 0, len(value))
		for _, item := range value {
			id, ok := item.(string)
			if !ok {
				return nil, errors.New("node_website_shared_invalid")
			}
			result = append(result, id)
		}
		return result, nil
	default:
		return nil, errors.New("node_website_shared_invalid")
	}
}
