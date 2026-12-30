package api

import (
	"reflect"
	"testing"
)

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
