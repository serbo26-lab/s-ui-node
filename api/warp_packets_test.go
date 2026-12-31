package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type packetProfileAPI struct {
	t       *testing.T
	engine  http.Handler
	admin   *http.Cookie
	options map[string]any
}

func newPacketProfileAPI(t *testing.T) *packetProfileAPI {
	t.Helper()
	engine := loginEngine(t)
	api := &packetProfileAPI{t: t, engine: engine, admin: signIntoPanel(t, engine, "admin", "admin")}
	first := api.read()
	if first["supports_initial_packets"] != true || first["supports_i1_modes"] != true {
		t.Fatal("missing packet capability")
	}
	api.options = first["defaults"].(map[string]any)
	return api
}

func (a *packetProfileAPI) read() map[string]any {
	a.t.Helper()
	return sessionResponse(a.t, sessionCall(a.engine, "/api/warp/profiles", nil, a.admin, ""), true).Obj.(map[string]any)
}

func (a *packetProfileAPI) stored() map[string]any {
	a.t.Helper()
	return a.read()["profiles"].([]any)[0].(map[string]any)["options"].(map[string]any)
}

func (a *packetProfileAPI) save(id int, wantErr string) {
	a.t.Helper()
	a.post(id, wantErr, false)
}

func (a *packetProfileAPI) post(id int, wantErr string, regenerate bool) {
	a.edit(id, wantErr, regenerate, "")
}

func (a *packetProfileAPI) edit(id int, wantErr string, regenerate bool, action string) {
	t := a.t
	t.Helper()
	payload := map[string]any{"id": id, "tag": "test", "options": a.options}
	if action != "" {
		payload["i1_generator_action"] = action
	}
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
	req.AddCookie(a.admin)
	w := httptest.NewRecorder()
	a.engine.ServeHTTP(w, req)
	m := sessionResponse(t, w, wantErr == "")
	if wantErr != "" && !strings.Contains(m.Msg, wantErr) {
		t.Fatalf("expected %s, got %s", wantErr, m.Msg)
	}
}

func TestWarpProfileClashRecovery(t *testing.T) {
	a := newPacketProfileAPI(t)
	const key = "clash_recovery"
	if a.options[key] != false {
		t.Fatal("recovery must be opt-in")
	}
	a.options[key] = true
	a.save(0, "")
	a.options = a.stored()
	delete(a.options, key)
	a.save(1, "")
	if a.stored()[key] != true {
		t.Fatal("older editor cleared recovery")
	}
	a.options[key] = false
	a.save(1, "")
	if a.stored()[key] != false {
		t.Fatal("explicit opt-out ignored")
	}
}

func TestWarpProfileInitialPackets(t *testing.T) {
	api := newPacketProfileAPI(t)
	opts, save, stored := api.options, api.save, api.stored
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
}

func TestWarpProfileHiddenManualEdit(t *testing.T) {
	api := newPacketProfileAPI(t)
	opts := api.options
	opts["i1_mode"], opts["i1"] = "manual", "<r 1000>"
	api.save(0, "")
	opts["initial"], opts["i1"], opts["mtu"] = false, "<r 2>\n<b 0xff>", 1320
	api.save(1, "")
	got := api.stored()
	if got["i1"] != "<r 1000>" || got["initial"] != false || got["mtu"] != float64(1320) {
		t.Fatal("failed to preserve the last good manual packet on disable")
	}
	opts["initial"] = true
	api.save(1, "warp_initial_manual")
}

func TestWarpProfileCustomQUICRoundTrip(t *testing.T) {
	api := newPacketProfileAPI(t)
	opts := api.options
	opts["i1_mode"], opts["domain"] = "quic", "quic.example.test"
	api.save(0, "")
	packet := api.stored()["i1"]
	opts["i1_mode"], opts["domain"], opts["i1_query"] = "dns", "query.example.test", "A"
	opts["saved_quic"], opts["saved_quic_domain"] = "untrusted", "untrusted.example"
	api.post(1, "", true)
	saved := api.stored()
	if saved["saved_quic"] != packet || saved["saved_quic_domain"] != "quic.example.test" || saved["domain"] != "query.example.test" {
		t.Fatal("stale renewal flag or untrusted fields changed the cached QUIC")
	}
	opts["i1_mode"], opts["domain"] = "quic", saved["saved_quic_domain"]
	delete(opts, "saved_quic")
	delete(opts, "saved_quic_domain")
	api.save(1, "")
	if got := api.stored(); got["i1"] != packet || got["custom_initial"] != true {
		t.Fatal("failed to restore the saved packet")
	}
}

func assertSavedPackets(t *testing.T, got, want map[string]any) {
	t.Helper()
	for _, key := range []string{"i2", "i3", "i4", "i5"} {
		if got[key] != want[key] || (want != nil && got[key] == nil) {
			t.Fatalf("unexpected saved value for %s", key)
		}
	}
}
