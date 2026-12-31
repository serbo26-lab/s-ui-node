package api

import (
	"reflect"
	"strings"
	"testing"
)

func TestSIPGeneratorSizeAndReuse(t *testing.T) {
	a := newPacketProfileAPI(t)
	recipe := map[string]any{
		"kind": "sip_options", "domain": "example.com", "host": "a.test", "port": 5060, "auto_ids": true,
	}
	a.options["i1_mode"], a.options["i1_generator"] = "manual", recipe
	a.edit(0, "", false, "set")
	saved := a.stored()
	if len(saved["i1"].(string)) != 6+2*251 {
		t.Fatal("wrong size for a short SIP host")
	}
	a.edit(1, "", false, "set")
	if !reflect.DeepEqual(saved, a.stored()) {
		t.Fatal("saving an unchanged profile rotated SIP IDs")
	}
	a.edit(1, "", false, "regenerate")
	if a.stored()["i1"] == saved["i1"] {
		t.Fatal("explicit renewal kept SIP IDs")
	}
	prefix := strings.Repeat(strings.Repeat("a", 63)+".", 3)
	recipe["domain"] = prefix + strings.Repeat("b", 61)
	recipe["host"] = prefix + strings.Repeat("c", 19)
	a.edit(1, "", false, "set")
	full := a.stored()
	if len(full["i1"].(string)) != 6+2*1350 {
		t.Fatal("SIP packet should fit the 1350-byte limit exactly")
	}
	recipe["port"] = 10000
	a.edit(1, "warp_initial_too_large", false, "set")
	if !reflect.DeepEqual(full, a.stored()) {
		t.Fatal("oversize SIP packet changed the saved profile")
	}
}

func TestGeneratorProfileLifecycle(t *testing.T) {
	a := newPacketProfileAPI(t)
	if len(a.read()["i1_generators"].([]any)) != 4 {
		t.Fatal("missing generator capabilities")
	}
	a.options["i1_mode"] = "quic"
	a.options["domain"] = "saved.example"
	a.save(0, "")
	quic := a.stored()["i1"]
	a.options["i1_mode"] = "manual"
	a.options["i1_generator"] = map[string]any{"kind": "stun_fingerprint"}
	a.edit(1, "", false, "set")
	saved := a.stored()
	if saved["saved_quic"] != quic || saved["i1"] == quic || saved["i1_mode"] != "manual" {
		t.Fatal("wrong manual projection")
	}
	a.edit(1, "", false, "set")
	if !reflect.DeepEqual(saved, a.stored()) {
		t.Fatal("unrelated save regenerated fingerprint")
	}
	a.options = a.stored()
	a.options["i1"] = "<r 15>"
	a.save(1, "warp_generator_conflict")
	if !reflect.DeepEqual(saved, a.stored()) {
		t.Fatal("legacy edit damaged generator")
	}
	for _, key := range []string{"i1", "i1_mode", "i1_generator", "i2", "i3", "i4", "i5"} {
		delete(a.options, key)
	}
	a.options["initial"] = false
	a.save(1, "")
	a.options["initial"] = true
	a.save(1, "")
	if !reflect.DeepEqual(saved, a.stored()) {
		t.Fatal("disabled packets did not survive an older editor")
	}
	a.options = a.stored()
	a.edit(1, "", false, "regenerate")
	after := a.stored()
	if after["i1"] == saved["i1"] || after["i2"] != saved["i2"] {
		t.Fatal("renewal changed wrong fields")
	}
	a.options = after
	a.options["i1_mode"] = "quic"
	a.options["domain"] = "saved.example"
	delete(a.options, "i1_generator")
	a.edit(1, "", false, "clear")
	if a.stored()["i1"] != quic || a.stored()["i1_generator"] != nil {
		t.Fatal("original QUIC not restored")
	}
}

func TestRejectGeneratorEditsAtomically(t *testing.T) {
	a := newPacketProfileAPI(t)
	a.save(0, "")
	saved := a.stored()
	a.options["i1_mode"] = "manual"
	recipe := map[string]any{"kind": "stun_priority", "priority": 0}
	a.options["i1_generator"] = recipe
	a.edit(1, "warp_stun_priority", false, "set")
	recipe["priority"] = 42
	a.edit(1, "warp_generator_action", false, "regenerate")
	a.edit(1, "warp_generator_action", false, "")
	a.options["i4"] = "<b 0xf>"
	a.edit(1, "warp_packet_i4", false, "set")
	if !reflect.DeepEqual(saved, a.stored()) {
		t.Fatal("failed attempt updated database")
	}
}
