package warp

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"github.com/miekg/dns"
)

func TestInitialDNS(t *testing.T) {
	for kind, code := range map[string]uint16{"A": dns.TypeA, "AAAA": dns.TypeAAAA} {
		o := Defaults()
		o.I1Mode, o.I1Query, o.Domain = dnsMode, kind, "Пример.test."
		requireOK(t, o.prepare(Options{}))
		if !strings.HasPrefix(o.I1, "<r 2><b 0x") || !strings.HasSuffix(o.I1, ">") {
			t.Fatal("missing random transaction ID")
		}
		wire, err := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(o.I1, "<r 2><b 0x"), ">"))
		requireOK(t, err)
		var m dns.Msg
		requireOK(t, m.Unpack(append([]byte{1, 2}, wire...)))
		want := dns.Question{Name: "xn--e1afmkfd.test.", Qtype: code, Qclass: dns.ClassINET}
		if m.Id != 258 || m.Response || !m.RecursionDesired || len(m.Question) != 1 || m.Question[0] != want {
			t.Fatal("wrong DNS question")
		}
		if o.awg()["i1"] != o.I1 || o.awg()["i2"] != *o.I2 {
			t.Fatal("unexpected packet export")
		}
	}
}

func TestInitialSTUN(t *testing.T) {
	for software, packet := range map[string]string{
		"":     "<b 0x000100002112a442><r 12>",
		"Lab":  "<b 0x000100082112a442><r 12><b 0x802200034c616200>",
		"Тест": "<b 0x0001000c2112a442><r 12><b 0x80220008d0a2d0b5d181d182>",
	} {
		o := Defaults()
		o.I1Mode, o.I1Software = stunMode, software
		requireOK(t, o.prepare(Options{}))
		if o.I1 != packet {
			t.Errorf("unexpected STUN length, padding or ID: %s", o.I1)
		}
	}
}

func TestInitialModeValidation(t *testing.T) {
	for _, tc := range []struct {
		mode, domain, software string
		size                   int
	}{
		{"unknown", "", "", 0}, {dnsMode, "", "", 0}, {dnsMode, "example.test", "", 0},
		{dnsMode, "https://example.test/", "", 0}, {stunMode, "", "x\n", 0},
		{stunMode, "", strings.Repeat("x", 128), 0}, {randomMode, "", "", 0}, {randomMode, "", "", 1351},
	} {
		o := Defaults()
		o.I1Mode, o.Domain, o.I1Software, o.I1Size = tc.mode, tc.domain, tc.software, tc.size
		if o.prepare(Options{}) == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
}

func TestInitialManual(t *testing.T) {
	for _, bad := range []string{"", "<b 0x>", "<b 0x0>", "<r 3>\n", "<t><t>", "<x>", "<r 0>", "<r -3>", "<r 1000><r 351>", "<r 8>tail", "junk<b 0x01>", "<r 1><wt 10>"} {
		o := Defaults()
		o.I1Mode, o.I1 = manualMode, bad
		if err := o.prepare(Options{}); err == nil || err.Error() != "warp_initial_manual" {
			t.Errorf("accepted %q", bad)
		}
	}
	o := Defaults()
	const expression = "<b 0x00aA><t><r 8><rd 3><rc 5>"
	o.I1Mode, o.I1 = manualMode, expression
	requireOK(t, o.prepare(Options{}))
	old := o
	old.Initial = false
	requireOK(t, old.prepare(o))
	if old.awg()["i1"] != nil || old.I1 != expression {
		t.Fatal("disabled packet changed")
	}
	edit := Defaults()
	requireOK(t, edit.prepare(old))
	if edit.I1 != expression || edit.I1Mode != manualMode {
		t.Fatal("lost manual template on older client save")
	}
	edit.I1Mode = "standard"
	requireOK(t, edit.prepare(o))
	if edit.I1 != strings.TrimSpace(standardInitial) {
		t.Fatal("failed to restore standard I1")
	}
}

func TestInitialLegacyBounds(t *testing.T) {
	for _, v3 := range []bool{false, true} {
		o := Defaults()
		o.Timings, o.Extensions = v3, false
		o.I1Mode = hybridMode
		requireOK(t, o.prepare(Options{}))
		if !validInitial(o.I1, o.randomLimit()) {
			t.Fatal("invalid hybrid for selected version")
		}
		o.I1Mode, o.I1Size = randomMode, 1000
		requireOK(t, o.prepare(Options{}))
		if o.I1 != "<r 1000>" {
			t.Fatal(o.I1)
		}
		o.I1Size = 1001
		if (o.prepare(Options{}) == nil) != v3 {
			t.Fatal("wrong I1 size limit")
		}
		if validInitial("<r 1000><r 345><t>", o.randomLimit()) != v3 {
			t.Fatal("wrong timestamp size")
		}
		o.I1Mode = "standard"
		for i := range 4 {
			fields := [4]*string{new("<r 8>"), new("<r 8>"), new("<r 8>"), new("<r 8>")}
			o.InitialPackets = InitialPackets{fields[0], fields[1], fields[2], fields[3]}
			*fields[i] = "<r 1000>"
			requireOK(t, o.prepare(Options{}))
			*o.fields()[i] = "<r 1001>"
			if (o.prepare(Options{}) == nil) != v3 {
				t.Errorf("wrong I%d size limit", i+2)
			}
			*o.fields()[i] = "<b 0x" + strings.Repeat("00", 1350) + ">"
			requireOK(t, o.prepare(Options{}))
		}
	}
}

func TestInitialRenewalAndProjection(t *testing.T) {
	db := testStore(t)
	o := Defaults()
	o.I1Mode, o.Domain = "quic", "example.test"
	save := func(renew bool) Options {
		t.Helper()
		requireOK(t, SaveProfile(db, Profile{ID: 1, Tag: "test", Options: o, RegenerateI1: renew}))
		var row model.WarpProfile
		requireOK(t, db.First(&row, 1).Error)
		var result Options
		requireOK(t, json.Unmarshal(row.Options, &result))
		return result
	}
	first := save(false)
	if same := save(false); same.I1 != first.I1 {
		t.Fatal("unexpected change")
	}
	next := save(true)
	if next.I1 == first.I1 || next.I1 == "" {
		t.Fatal("renewal failed")
	}
	o.I1Mode, o.Domain, o.I1Query = dnsMode, "query.example.test", "A"
	o.SavedQUIC, o.SavedQUICDomain = "untrusted", "untrusted.example"
	advanced := save(false)
	if advanced.I1 == next.I1 {
		t.Fatal("missing DNS")
	}
	if advanced.SavedQUICDomain != next.Domain || advanced.SavedQUIC != next.I1 {
		t.Fatal("server did not preserve the QUIC name and packet")
	}
	advanced.useQUICInitial()
	if advanced.I1 != next.I1 {
		t.Fatal("overwrote saved QUIC")
	}
	// Save a different Clash-only mode, then return to the original SNI.
	o.I1Mode, o.Domain = stunMode, ""
	if row := save(true); row.SavedQUICDomain != next.Domain || row.SavedQUIC != next.I1 {
		t.Fatal("changing Clash modes discarded the saved QUIC")
	}
	o.I1Mode, o.Domain = "quic", "EXAMPLE.test."
	reused := save(false)
	if reused.I1 != next.I1 || reused.Domain != next.Domain || reused.SavedQUIC != "" {
		t.Fatal("same SNI did not restore the original QUIC packet")
	}
	o.I1Mode, o.Domain = hybridMode, ""
	save(false)
	o.I1Mode, o.Domain = "quic", next.Domain
	renewed := save(true)
	if renewed.I1 == next.I1 || renewed.I1 == "" {
		t.Fatal("explicit renewal reused the cached packet")
	}
	o.I1Mode = randomMode
	o.I1Size = 32
	save(false)
	o.I1Mode, o.Domain = "quic", "other.example.test"
	if changed := save(false); changed.I1 == renewed.I1 || changed.I1 == "" {
		t.Fatal("reused a packet for another SNI")
	}
}

func TestDisabledManualDraft(t *testing.T) {
	for _, previousMode := range []string{"standard", "quic", dnsMode, manualMode} {
		t.Run(previousMode, func(t *testing.T) {
			old := Defaults()
			old.I1Mode, old.Domain, old.I1Query, old.I1 = previousMode, "lab.example", "A", "<r 3>"
			requireOK(t, old.prepare(Options{}))
			for _, invalid := range []string{"", "<r 2>\n<b 0xff>", "<r 0>"} {
				o := Defaults()
				o.Initial, o.I1Mode, o.I1 = false, manualMode, invalid
				o.MTU = 1300
				requireOK(t, o.prepare(old))
				if o.I1 != old.I1 || o.Domain != old.Domain || o.InitialChoice != old.InitialChoice ||
					o.CustomInitial != old.CustomInitial || o.MTU != 1300 || o.awg()["i1"] != nil {
					t.Fatal("hidden draft replaced the stored packet or blocked other edits")
				}
				restored := o
				restored.Initial = true
				requireOK(t, restored.prepare(o))
				if restored.I1 != old.I1 {
					t.Fatal("lost the saved I1 on reactivation")
				}
			}
		})
	}
	o := Defaults()
	o.Initial, o.I1Mode, o.I1 = false, manualMode, "<r 2>\n"
	requireOK(t, o.prepare(Options{}))
	if o.I1 != "" || o.I1Mode != "" {
		t.Fatal("a new disabled profile stored invalid manual input")
	}
}
