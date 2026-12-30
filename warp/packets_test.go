package warp

import (
	"reflect"
	"strings"
	"testing"
)

func TestInitialPacketFormats(t *testing.T) {
	for _, value := range []string{"<b 0x00aA>", "<r 1>", "<r 1350>", "<b 0x" + strings.Repeat("AB", 1350) + ">", strings.TrimSpace(standardInitial)} {
		o := Defaults()
		o.I2 = new("  " + value + "  ")
		requireOK(t, o.prepare(Options{}))
		if o.awg()["i2"] != value {
			t.Fatal("changed packet contents")
		}
	}
	for _, bad := range []string{"<b 0x123>", "<b 0x>", "<b 0xGG>", "<b 0x" + strings.Repeat("00", 1351) + ">",
		"<r 0>", "<r 1351>", "<r +3>", "<r -1>", "<r 3.5>", "<r 8>\n", "\t<r 1>", "<r 1>\u2028", "<r 1>\x00", "<t>", "<r 1><r 2>", "text<r 8>"} {
		o := Defaults()
		o.I4 = &bad
		if err := o.prepare(Options{}); err == nil || err.Error() != "warp_packet_i4" {
			t.Errorf("missing I4 error for %.20q: %v", bad, err)
		}
	}
}

func TestInitialPacketVersionAndGaps(t *testing.T) {
	for mask := 0; mask < 16; mask++ {
		o := Defaults()
		o.Timings, o.Extensions = mask&1 != 0, mask&2 != 0
		o.DisableCookies, o.RandomTrailers = mask&4 != 0, mask&8 != 0
		o.InitialPackets = InitialPackets{I5: new("<r 8>")}
		err := o.prepare(Options{})
		wantV3 := o.Timings || (o.Extensions && (o.DisableCookies || o.RandomTrailers))
		if !wantV3 {
			assertLegacySequence(t, o, err)
			continue
		}
		requireOK(t, err)
		got := o.awg()
		if got["version"] != 3 || got["i5"] != *o.I5 || got["i2"] != nil || got["i3"] != nil || got["i4"] != nil {
			t.Fatal("renumbered sparse packets")
		}
	}
}

func assertLegacySequence(t *testing.T, o Options, err error) {
	t.Helper()
	if err == nil || err.Error() != "warp_packet_gap_i5" {
		t.Fatal("expected a legacy gap error for I5", err)
	}
	o.I2, o.I3, o.I4 = new("<r 8>"), new("<r 8>"), new("<b 0xff>")
	requireOK(t, o.prepare(Options{}))
	if o.awg()["version"] != nil || o.awg()["i4"] != *o.I4 {
		t.Fatal("changed legacy packet sequence")
	}
}

func TestDormantInitialPackets(t *testing.T) {
	o := Defaults()
	o.CustomInitial, o.Domain = true, "quic.example.test"
	o.I2 = new("<b 0x00Fe>")
	requireOK(t, o.prepare(Options{}))
	disabled := o
	disabled.Initial = false
	disabled.I3 = new("not ready")
	requireOK(t, disabled.prepare(o))
	if disabled.awg()["i1"] != nil || disabled.awg()["i2"] != nil || disabled.awg()["i3"] != nil {
		t.Fatal("published disabled packets")
	}
	next := disabled
	next.Initial = true
	if next.prepare(disabled) == nil {
		t.Fatal("accepted invalid packet on reactivation")
	}
	next.I3 = new("")
	requireOK(t, next.prepare(disabled))
	if next.I1 != o.I1 || next.awg()["i2"] != *o.I2 || next.I3 != nil {
		t.Fatal("lost custom I1 or packet on reactivation")
	}
	next.Domain = "other.example.test"
	requireOK(t, next.prepare(o))
	if next.I1 == o.I1 || next.awg()["i2"] != *o.I2 {
		t.Fatal("domain should change only I1")
	}
}

func TestInitialPacketsStayWithClashProfile(t *testing.T) {
	db := testStore(t)
	o := Defaults()
	o.InitialPackets = InitialPackets{I2: new(""), I3: new(""), I4: new(""), I5: new("")}
	for id, tag := range []string{"primary", "alternate"} {
		requireOK(t, SaveProfile(db, Profile{ID: uint(id + 1), Tag: tag, Options: o}))
	}
	client := assigned(t, db, 1, 2)
	if drain(t, db, 0) != 6 {
		t.Fatal("expected three slots for each profile")
	}
	before, err := Subscription(db, client)
	requireOK(t, err)
	legacy, err := SubscriptionForClash(db, client)
	requireOK(t, err)
	if !reflect.DeepEqual(before, legacy) {
		t.Fatal("changed legacy Clash export")
	}
	o.I3 = new("<r 8>")
	o.I5 = new(strings.TrimSpace(standardInitial))
	requireOK(t, SaveProfile(db, Profile{ID: 1, Tag: "primary", Options: o}))
	clash, err := SubscriptionForClash(db, client)
	requireOK(t, err)
	if len(clash) != 6 || drain(t, db, 0) != 0 {
		t.Fatal("packet edit affected registrations")
	}
	for i, tunnel := range clash {
		awg := tunnel.Proxy["amnezia-wg-option"].(map[string]any)
		if tunnel.ProfileID == 1 {
			if awg["i3"] != *o.I3 || awg["i5"] != *o.I5 {
				t.Fatal("wrong packet or slot")
			}
			delete(awg, "i3")
			delete(awg, "i5")
		}
		if !reflect.DeepEqual(tunnel, before[i]) {
			t.Fatal("changed unrelated settings or credentials")
		}
	}
	after, err := Subscription(db, client)
	requireOK(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("Clash packets leaked into Shadowrocket")
	}
}
