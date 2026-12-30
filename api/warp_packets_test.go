package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWarpProfileInitialPackets(t *testing.T) {
	engine := loginEngine(t)
	admin := signIntoPanel(t, engine, "admin", "admin")
	read := func() map[string]any {
		t.Helper()
		return sessionResponse(t, sessionCall(engine, "/api/warp/profiles", nil, admin, ""), true).Obj.(map[string]any)
	}
	first := read()
	if first["supports_initial_packets"] != true || first["supports_i1_modes"] != true {
		t.Fatal("missing packet capability")
	}
	opts := first["defaults"].(map[string]any)
	post := func(id int, wantErr string, regenerate bool) {
		t.Helper()
		payload := map[string]any{"id": id, "tag": "test", "options": opts}
		if regenerate {
			payload["regenerate_i1"] = true
		}
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, panelTestURL+"/api/warp/save", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", panelTestURL)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.AddCookie(admin)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		m := sessionResponse(t, w, wantErr == "")
		if wantErr != "" && !strings.Contains(m.Msg, wantErr) {
			t.Fatalf("expected %s, got %s", wantErr, m.Msg)
		}
	}
	save := func(id int, wantErr string) {
		t.Helper()
		post(id, wantErr, false)
	}
	stored := func() map[string]any {
		t.Helper()
		return read()["profiles"].([]any)[0].(map[string]any)["options"].(map[string]any)
	}
	save(0, "")
	original := stored()
	assertSavedPackets(t, original, opts)
	for _, key := range []string{"i2", "i3", "i4", "i5"} {
		opts[key] = ""
	}
	opts["jc"], opts["jmin"], opts["jmax"] = 6, 10, 50
	save(1, "")
	assertSavedPackets(t, stored(), nil)
	opts["i2"], opts["i5"] = " <b 0x00Aa> ", "<r 8>"
	save(1, "")
	delete(opts, "i2")
	delete(opts, "i5")
	opts["mtu"] = 1300
	save(1, "")
	opts["timings"], opts["extensions"] = false, false
	save(1, "warp_packet_gap_i5")
	opts["initial"], opts["i2"] = false, "<r 8>\n"
	save(1, "warp_packet_i2")
	opts["initial"], opts["i2"] = true, "<b 0xf>"
	save(1, "warp_packet_i2")
	opts["i6"] = "<r 8>"
	save(1, "warp_invalid")
	delete(opts, "i6")
	got := stored()
	if got["mtu"] != float64(1300) || got["i1"] != original["i1"] || got["i2"] != "<b 0x00Aa>" || got["i5"] != "<r 8>" || got["timings"] != true {
		t.Fatal("legacy or rejected edit changed saved packets")
	}
	opts["i2"], opts["i5"] = "<b 0x00Aa>", "  "
	save(1, "")
	if got := stored(); got["i5"] != nil || got["i2"] != "<b 0x00Aa>" {
		t.Fatal("clear must affect only I5")
	}
	opts["i1_mode"], opts["i1_query"], opts["domain"] = "dns", "AAAA", "test.example"
	save(1, "")
	if !strings.HasPrefix(stored()["i1"].(string), "<r 2><b 0x") {
		t.Fatal("missing DNS template")
	}
	opts["i1_mode"], opts["i1"] = "manual", "<b 0x><r 2>"
	save(1, "warp_initial_manual")
	opts["i1"], opts["i2"] = "<r 1000>", "<r 1001>"
	save(1, "warp_packet_i2")
	if stored()["i1_mode"] != "dns" {
		t.Fatal("failed validation changed settings")
	}
	opts["timings"] = true
	save(1, "")
	if stored()["i1"] != "<r 1000>" || stored()["i2"] != "<r 1001>" {
		t.Fatal("missing manual packet")
	}
	t.Run("hidden manual edit", func(t *testing.T) {
		opts["initial"], opts["i1"], opts["mtu"] = false, "<r 2>\n<b 0xff>", 1320
		save(1, "")
		got := stored()
		if got["i1"] != "<r 1000>" || got["initial"] != false || got["mtu"] != float64(1320) {
			t.Fatal("failed to preserve the last good manual packet on disable")
		}
		opts["initial"] = true
		save(1, "warp_initial_manual")
	})
	t.Run("custom QUIC round trip", func(t *testing.T) {
		opts = stored()
		opts["initial"], opts["i1_mode"], opts["domain"] = true, "quic", "quic.example.test"
		save(1, "")
		packet := stored()["i1"]
		opts["i1_mode"], opts["domain"], opts["i1_query"] = "dns", "query.example.test", "A"
		opts["saved_quic"], opts["saved_quic_domain"] = "untrusted", "untrusted.example"
		post(1, "", true)
		opts = stored()
		if opts["saved_quic"] != packet || opts["saved_quic_domain"] != "quic.example.test" || opts["domain"] != "query.example.test" {
			t.Fatal("stale renewal flag or untrusted fields changed the cached QUIC")
		}
		opts["i1_mode"], opts["domain"] = "quic", opts["saved_quic_domain"]
		delete(opts, "saved_quic")
		delete(opts, "saved_quic_domain")
		save(1, "")
		if got := stored(); got["i1"] != packet || got["custom_initial"] != true {
			t.Fatal("failed to restore the saved packet")
		}
	})
}

func assertSavedPackets(t *testing.T, got, want map[string]any) {
	t.Helper()
	for _, key := range []string{"i2", "i3", "i4", "i5"} {
		if got[key] != want[key] || (want != nil && got[key] == nil) {
			t.Fatalf("unexpected saved value for %s", key)
		}
	}
}
