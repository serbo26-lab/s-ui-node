package nodewebsite

import (
	"encoding/base64"
	"testing"
)

func TestRealityIdentityNormalizesX25519ScalarAndShortIDs(t *testing.T) {
	first := sharedInbound("first", "vless", "reality")
	second := sharedInbound("second", "vless", "reality")
	reality := func(in map[string]any) map[string]any { return in["tls"].(map[string]any)["reality"].(map[string]any) }
	key := make([]byte, 32)
	key[0], key[31] = 7, 192
	reality(second)["private_key"] = base64.RawURLEncoding.EncodeToString(key)
	reality(first)["short_id"], reality(second)["short_id"] = []any{"12"}, []any{"1200000000000000"}
	a, err := RealityAuthKeys(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := RealityAuthKeys(second)
	if err != nil || len(a) != 1 || len(b) != 1 || a[0] != b[0] {
		t.Fatal("equivalent native authentication sets were treated as distinct", err)
	}
	if _, _, err := Build(sharedConfig(t, first, second), allocator()); err == nil {
		t.Fatal("overlapping native authentication sets acquired one socket")
	}
	reality(second)["short_id"] = []any{"13"}
	if _, _, err := Build(sharedConfig(t, first, second), allocator()); err != nil {
		t.Fatal("disjoint native authentication sets could not share a socket", err)
	}
}

func TestRealityIdentityRejectsMalformedKeyAndOversizedShortID(t *testing.T) {
	for _, shortID := range []any{[]any{"112233445566778899"}, []any{"1"}, []any{1}} {
		in := sharedInbound("invalid", "vless", "reality")
		in["tls"].(map[string]any)["reality"].(map[string]any)["short_id"] = shortID
		if _, err := RealityAuthKeys(in); err == nil {
			t.Fatal("invalid short ID was accepted")
		}
	}
	in := sharedInbound("invalid-key", "vless", "reality")
	in["tls"].(map[string]any)["reality"].(map[string]any)["private_key"] = "invalid"
	if _, err := RealityAuthKeys(in); err == nil {
		t.Fatal("invalid key was accepted")
	}
}
