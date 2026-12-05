package suicompat

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChangePreservesStockHistoryAndDropsExtensionPayloads(t *testing.T) {
	for _, key := range []string{"inbounds", "outbounds", "endpoints", "services", "tls", "config", "users", "tokens"} {
		original := json.RawMessage(`{"id":1,"tag":"fixture","password":"fixture-supported-secret"}`)
		got, ok := Change(key, original)
		if !ok || string(got) != string(original) {
			t.Fatalf("stock history was changed: %s", key)
		}
		if _, ok := Change(key, json.RawMessage(`{"id":1,"nested":{"node_installation":{"password":"fixture-extension"}}}`)); ok {
			t.Fatalf("nested extension payload retained: %s", key)
		}
	}
	cleaned, ok := Change("clients", json.RawMessage(`[{"id":9,"config":{"vless":{"uuid":"fixture-id"},"extended_only":{"password":"fixture-extension"}},"nodes":[1],"remark":"kept"}]`))
	if !ok || strings.Contains(string(cleaned), "fixture-extension") || strings.Contains(string(cleaned), "nodes") || !strings.Contains(string(cleaned), "fixture-id") || !strings.Contains(string(cleaned), "kept") {
		t.Fatal("client change was not projected onto stock fields")
	}
}
