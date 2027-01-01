package warp

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func (o *Options) prepare(previous Options) error {
	return o.prepareForSave(previous, false)
}

func TestConsumerPorts(t *testing.T) {
	for _, port := range []uint16{2408, 500, 1701, 4500} {
		o := Defaults()
		o.Port = port
		requireOK(t, o.prepare(Options{}))
		proxy, err := o.proxy("sample", Credentials{})
		requireOK(t, err)
		if proxy["port"] != port {
			t.Fatal("port changed", port)
		}
	}
}

func TestOptionalAWGRanges(t *testing.T) {
	o := Defaults()
	o.Ranges["rekey-timeout"] = ""
	if err := o.prepare(Options{}); err != nil {
		t.Fatal(err)
	}
	got := o.awg()
	if _, ok := got["rekey-timeout"]; ok || got["keepalive-timeout"] != "9-16" {
		t.Fatal("only the cleared range should be omitted")
	}
	for key := range o.Ranges {
		o.Ranges[key] = ""
	}
	if err := o.prepare(Options{}); err != nil {
		t.Fatal(err)
	}
	got = o.awg()
	for key := range o.Ranges {
		if _, ok := got[key]; ok {
			t.Fatalf("unexpected range %s", key)
		}
	}
	delete(o.Ranges, "rekey-timeout")
	o.Ranges["unknown"] = ""
	if o.validateRanges() == nil {
		t.Fatal("accepted unknown range")
	}
}

func TestDefaultProfileResolvers(t *testing.T) {
	o := Defaults()
	if !o.IPv6 || !o.RemoteDNS || o.DNSMode != "custom" || len(o.CustomDNS) != 2 {
		t.Fatal("expected a dual-stack profile with two editable resolvers")
	}
	google := Options{DNSMode: "google", RemoteDNS: true}
	ipv4, err := google.dns()
	if err != nil || !reflect.DeepEqual(ipv4, o.CustomDNS) {
		t.Fatal("initial resolvers must match the IPv4 entries in the catalog")
	}
	o.CustomDNS[0] = "192.0.2.53"
	if !reflect.DeepEqual(Defaults().CustomDNS, ipv4) {
		t.Fatal("editing one profile changed the defaults")
	}
	google.IPv6 = true
	dual, err := google.dns()
	if err != nil || len(dual) <= len(ipv4) || !reflect.DeepEqual(dual, presets.DNS["google"]) {
		t.Fatal("saved Google profiles must retain their IPv6 resolvers")
	}
}

func TestDefaultProfile(t *testing.T) {
	o := Defaults()
	if err := o.prepare(Options{}); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256([]byte(o.I1))) != "601f812bd8957e2d32428f6ad00690f2a9700cf14f83e3f7eb282bda0b01e1c2" {
		t.Fatal("standard I1 changed")
	}
	want := map[string]any{
		"version": 3, "jc": 12, "jmin": 24, "jmax": 1250, "i1": o.I1,
		"i2": "<b 0x0102030405060708>", "i3": "<b 0x3e3f404142434445>",
		"i4": "<b 0x7b7c7d7e7f808182>", "i5": "<b 0xb8b9babbbcbdbebf>",
		"content-padding-addition": "27-97", "rekey-after-time": "116-131", "rekey-timeout": "6-9",
		"reject-after-time": "171-196", "keepalive-timeout": "9-16", "max-handshake-attempts": "18-26",
		"disable-cookies": true,
	}
	if !reflect.DeepEqual(o.awg(), want) {
		t.Fatal("AWG default mismatch")
	}
	o.RandomTrailers = true
	for mask := 0; mask < 16; mask++ {
		o.Noise = mask&1 != 0
		o.Initial = mask&2 != 0
		o.Timings = mask&4 != 0
		o.Extensions = mask&8 != 0
		block := o.awg()
		if (block["version"] == 3) != (o.Timings || o.Extensions) || (block["i1"] != nil) != o.Initial || (block["jc"] != nil) != o.Noise || (block["rekey-timeout"] != nil) != o.Timings || (block["random-trailers"] != nil) != o.Extensions {
			t.Fatalf("mask %d", mask)
		}
	}
	o.Noise, o.Initial, o.Timings, o.RandomTrailers, o.DisableCookies = false, false, false, false, false
	o.CustomDNS = []string{" 192.0.2.1 ", "2001:db8::1", "192.0.2.2"}
	o.DNSMode = "custom"
	o.IPv6 = false
	o.Persistent = false
	o.RefreshIPAfter = 0
	p, err := o.proxy("sample", Credentials{})
	if err != nil || !reflect.DeepEqual(p["dns"], []string{"192.0.2.1", "192.0.2.2"}) || !reflect.DeepEqual(p["allowed-ips"], []string{"0.0.0.0/0"}) {
		t.Fatal("IPv4 DNS or routes")
	}
	for _, key := range []string{"amnezia-wg-option", "ipv6", "persistent-keepalive", "refresh-server-ip-interval"} {
		if _, ok := p[key]; ok {
			t.Fatal("unexpected", key)
		}
	}
}

func TestProfileValidation(t *testing.T) {
	for field, breakIt := range map[string]func(*Options){
		"domain":    func(o *Options) { o.CustomInitial = true; o.Domain = "https://example.test/" },
		"mtu":       func(o *Options) { o.MTU = 1279 },
		"port":      func(o *Options) { o.Port = 443 },
		"endpoint":  func(o *Options) { o.Server = "162.159.193.1" },
		"dns":       func(o *Options) { o.DNSMode = "custom"; o.CustomDNS = []string{"2001:db8::1"}; o.IPv6 = false },
		"dns list":  func(o *Options) { o.DNSMode = "custom"; o.CustomDNS = []string{"192.0.2.1;192.0.2.2"} },
		"keepalive": func(o *Options) { o.Persistent = true; o.Keepalive = 0 },
		"junk":      func(o *Options) { o.JMin = o.JMax + 1 },
		"range":     func(o *Options) { o.Ranges["rekey-timeout"] = "6- 9" },
		"extra":     func(o *Options) { o.Ranges["i2"] = "1-2" },
	} {
		o := Defaults()
		breakIt(&o)
		if o.validate() == nil {
			t.Error("accepted invalid", field)
		}
	}
}
func TestCustomInitialIsStable(t *testing.T) {
	o := Defaults()
	o.CustomInitial = true
	o.Domain = "quic.example.test"
	if err := o.prepare(Options{}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(o.I1, "<b 0xc") || len(o.I1) < 2400 {
		t.Fatal("missing QUIC Initial")
	}
	edit := o
	edit.JC, edit.JMin, edit.JMax = 16, 40, 70
	edit.I1 = "ignored"
	if err := edit.prepare(o); err != nil || edit.I1 != o.I1 {
		t.Fatal("initial regenerated")
	}
	edit.Domain = "new.example.test"
	if err := edit.prepare(o); err != nil || edit.I1 == o.I1 {
		t.Fatal("new domain ignored")
	}
	disabled := o
	disabled.Initial = false
	if err := disabled.prepare(o); err != nil || disabled.I1 != o.I1 {
		t.Fatal("disabled block lost its saved initial")
	}
	edit = disabled
	edit.Initial = true
	if err := edit.prepare(disabled); err != nil || edit.I1 != o.I1 {
		t.Fatal("reenabling replaced an unchanged initial")
	}
	disabled.Domain = "new.example.test"
	requireOK(t, disabled.prepare(o))
	edit = disabled
	edit.Initial = true
	if err := edit.prepare(disabled); err != nil || edit.I1 == o.I1 || edit.I1 == "" {
		t.Fatal("reenabling reused a packet for the old domain")
	}
}

func TestDisabledAWGBlocksDoNotValidateDormantValues(t *testing.T) {
	for _, test := range []struct {
		name   string
		set    func(*Options)
		enable func(*Options)
	}{
		{"initial", func(o *Options) { o.Initial = false; o.CustomInitial = true; o.Domain = "" }, func(o *Options) { o.Initial = true }},
		{"noise", func(o *Options) { o.Noise = false; o.JMin = o.JMax + 1 }, func(o *Options) { o.Noise = true }},
		{"timings", func(o *Options) { o.Timings = false; o.Ranges["rekey-timeout"] = "invalid" }, func(o *Options) { o.Timings = true }},
	} {
		t.Run(test.name, func(t *testing.T) {
			o := Defaults()
			test.set(&o)
			requireOK(t, o.prepare(Options{}))
			test.enable(&o)
			if o.prepare(Options{}) == nil {
				t.Fatal("enabled block accepted an invalid value")
			}
		})
	}
}

func TestWireGuardIntervals(t *testing.T) {
	o := Defaults()
	p, err := o.proxy("sample", Credentials{})
	requireOK(t, err)
	if p["persistent-keepalive"] != uint16(25) || p["refresh-server-ip-interval"] != uint16(30) {
		t.Fatal("missing WireGuard defaults")
	}
	o.Persistent = false
	o.RefreshIPAfter = 45
	p, err = o.proxy("sample", Credentials{})
	requireOK(t, err)
	if p["persistent-keepalive"] != nil || p["refresh-server-ip-interval"] != uint16(45) {
		t.Fatal("intervals must be independent")
	}
	o.Server = "162.159.192.1"
	p, err = o.proxy("sample", Credentials{})
	requireOK(t, err)
	if p["refresh-server-ip-interval"] != nil {
		t.Fatal("fixed IP cannot be refreshed")
	}
}
