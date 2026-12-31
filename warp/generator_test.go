package warp

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash/crc32"
	"reflect"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

func sampleGenerators() []InitialGenerator {
	return []InitialGenerator{
		{Kind: ednsKind, Domain: "Example.com.", Query: "A", UDPSize: 1232},
		{Kind: priorityKind, Priority: 1862270975},
		{Kind: fingerprintKind},
		{Kind: sipKind, Domain: "example.com", Host: "client.example.test", Port: 5060, AutoIDs: new(true)},
	}
}

func compileInitial(t *testing.T, g InitialGenerator, packets InitialPackets) Options {
	t.Helper()
	p := Profile{Options: Defaults(), GeneratorAction: "set"}
	p.Options.Generator = &g
	p.Options.I1Mode = manualMode
	p.Options.InitialPackets = packets
	requireOK(t, p.applyGenerator(Options{}))
	requireOK(t, p.Options.prepareForSave(Options{}, false))
	return p.Options
}

func TestInitialGeneratorsAcrossPacketSets(t *testing.T) {
	same, rand := new("<b 0x00ff>"), new("<r 8>")
	for _, g := range sampleGenerators() {
		for _, set := range []InitialPackets{
			{}, Defaults().InitialPackets, {same, same, same, same},
			{rand, new("<r 16>"), new("<r 24>"), new("<r 32>")},
			{rand, nil, same, new("<b 0xAA>")},
		} {
			o := compileInitial(t, g, set)
			raw, err := json.Marshal(o)
			requireOK(t, err)
			var again Options
			requireOK(t, json.Unmarshal(raw, &again))
			if !reflect.DeepEqual(again, o) || !reflect.DeepEqual(set, again.InitialPackets) {
				t.Fatalf("round trip failed for %s", g.Kind)
			}
			out := again.awg()
			if out["i1"] != o.I1 || out["i1_generator"] != nil {
				t.Fatal("invalid subscription")
			}
			again.useQUICInitial()
			if again.Generator != nil || again.I1 != strings.TrimSpace(standardInitial) {
				t.Fatal("generator leaked to other clients")
			}
		}
	}
}

func TestInitialGeneratorWireBytes(t *testing.T) {
	gs := sampleGenerators()
	expr := func(g InitialGenerator) string { return compileInitial(t, g, InitialPackets{}).I1 }
	for _, q := range []string{"A", "AAAA"} {
		gs[0].Query = q
		buf, err := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(expr(gs[0]), "<r 2><b 0x"), ">"))
		requireOK(t, err)
		var msg dns.Msg
		requireOK(t, msg.Unpack(append([]byte{0, 1}, buf...)))
		opt := msg.IsEdns0()
		if len(buf) != 38 || opt == nil || opt.UDPSize() != 1232 || opt.Version() != 0 || opt.Do() || msg.Question[0].Qtype != dns.StringToType[q] {
			t.Fatal("invalid EDNS0")
		}
	}
	if expr(gs[1]) != "<b 0x000100082112a442><r 12><b 0x002400046effffff>" {
		t.Fatal("invalid PRIORITY")
	}
	decode := func(g InitialGenerator) []byte {
		buf, err := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(expr(g), "<b 0x"), ">"))
		requireOK(t, err)
		return buf
	}
	b := decode(gs[2])
	if len(b) != 28 || hex.EncodeToString(b[:8]) != "000100082112a442" || hex.EncodeToString(b[20:24]) != "80280004" || binary.BigEndian.Uint32(b[24:])^0x5354554e != crc32.ChecksumIEEE(b[:20]) {
		t.Fatal("invalid FINGERPRINT")
	}
	sip := string(decode(gs[3]))
	if len(sip) != 290 || strings.Count(sip, "\r\n") != 9 || !strings.HasSuffix(sip, "Content-Length: 0\r\n\r\n") {
		t.Fatal("invalid SIP framing")
	}
	manual := gs[3]
	manual.AutoIDs = new(false)
	manual.Branch, manual.Tag, manual.CallID = "0123456789abcdef", "1123456789abcdef", "2123456789abcdef"
	s := string(decode(manual))
	for _, want := range []string{"branch=z9hG4bK" + manual.Branch, ";tag=" + manual.Tag, "Call-ID: " + manual.CallID + "@" + manual.Host} {
		if !strings.Contains(s, want) {
			t.Fatal("manual ID missing")
		}
	}
}

func TestGeneratorBoundaries(t *testing.T) {
	for _, n := range []int64{1, 2147483647} {
		g := InitialGenerator{Kind: priorityKind, Priority: n}
		requireOK(t, g.validate())
	}
	for _, g := range []InitialGenerator{
		{Kind: priorityKind, Priority: 2147483648}, {Kind: ednsKind, UDPSize: 511},
		{Kind: ednsKind, UDPSize: 65536}, {Kind: ednsKind, UDPSize: 1232, Query: "A", Domain: "bad\n.test"},
		{Kind: ednsKind, UDPSize: 1232, Query: "A", Domain: "１２.３４"},
		{Kind: ednsKind, UDPSize: 1232, Query: "TXT", Domain: "dns.test"},
		{Kind: fingerprintKind, Priority: 1}, {Kind: sipKind, Port: 65536}, {Kind: sipKind, Port: 0},
		{Kind: sipKind, Port: 1, AutoIDs: new(false)}, {Kind: sipKind, Port: 1, AutoIDs: new(true), Host: "host.test\r\n", Domain: "a.test"},
		{Kind: "unknown"},
	} {
		if g.validate() == nil {
			t.Fatalf("accepted invalid %s", g.Kind)
		}
	}
}
