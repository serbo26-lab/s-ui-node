package personalwg

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func dummyKey(b byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
}

func sample() string {
	return "[Interface]\nPrivateKey = " + dummyKey(1) + "\nAddress = 192.0.2.1/32\n" +
		"[Peer]\nPublicKey = " + dummyKey(2) + "\nEndpoint = wg.invalid:1234\nAllowedIPs = 192.0.2.0/24\n"
}

func withOptions(extra string) string {
	return strings.Replace(sample(), "[Peer]", extra+"\n[Peer]", 1)
}

func TestPersonalAndLinkProjection(t *testing.T) {
	raw := strings.Replace(withOptions("DNS = 192.0.2.53, 2001:db8::53\nUDP = false\nRemoteDNSResolve = true\nMTU = 1280"), "192.0.2.1/32", "192.0.2.1/32, 2001:db8::1/128", 1)
	raw = strings.Replace(raw, "wg.invalid", "[2001:db8::2]", 1)
	raw = strings.Replace(raw, "192.0.2.0/24", "192.0.2.0/24, 2001:db8::/64 # test", 1)
	raw += "PresHaredKey = " + dummyKey(3) + "\nReserved = 0, 1, 255\nPersistentKeepalive = 0\n"
	p, err := Parse(" Ж ", "\ufeff"+strings.ReplaceAll(raw, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]any{
		"name": "Ж", "type": "wireguard", "server": "2001:db8::2", "port": 1234,
		"private-key": dummyKey(1), "public-key": dummyKey(2), "pre-shared-key": dummyKey(3),
		"ip": "192.0.2.1", "ipv6": "2001:db8::1", "allowed-ips": []string{"192.0.2.0/24", "2001:db8::/64"},
		"dns": []string{"192.0.2.53", "2001:db8::53"}, "reserved": []int{0, 1, 255},
		"remote-dns-resolve": true, "udp": false, "mtu": uint64(1280), "persistent-keepalive": uint64(0),
	}
	if !reflect.DeepEqual(p, expected) {
		t.Fatal("wrong WG fields or key roles")
	}
	q := url.Values{
		"publickey": {dummyKey(2)}, "pre-shared-key": {dummyKey(3)}, "address": {"192.0.2.1/32,2001:db8::1/128"},
		"allowed-ips": {"192.0.2.0/24,2001:db8::/64"}, "dns": {"192.0.2.53,2001:db8::53"}, "reserved": {"0,1,255"},
		"remote-dns-resolve": {"true"}, "udp": {"false"}, "mtu": {"1280"}, "persistent-keepalive": {"0"},
	}
	u := &url.URL{Scheme: "wireguard", User: url.User(dummyKey(1)), Host: "[2001:db8::2]:1234", RawQuery: q.Encode(), Fragment: "Ж"}
	fromURI, why := FromLink(u, 1234)
	if why != "" || !reflect.DeepEqual(fromURI, expected) {
		t.Fatal("URI and file diverged", why)
	}
	for suffix, reason := range map[string]string{"&jc=2": "wgExtension", "&udp=1": "invalid", "&dns=": "invalid", "&%zz": "address"} {
		u.RawQuery = q.Encode() + suffix
		if result, got := FromLink(u, 1234); got != reason || result != nil {
			t.Error("legacy URI accepted an extension or changed its rejection reason")
		}
	}
	// The pre-existing URI path allows omitted routes. New file imports do not.
	q.Del("allowed-ips")
	u.RawQuery = q.Encode()
	if result, got := FromLink(u, 1234); got != "" || result["allowed-ips"] != nil {
		t.Fatal("implicit route added to a legacy link")
	}
}

func TestLinkErrorReasons(t *testing.T) {
	u := &url.URL{User: url.User(dummyKey(1)), Host: "wg.invalid:1234"}
	q := url.Values{"address": {"192.0.2.1/32"}}
	u.RawQuery = q.Encode()
	if p, reason := FromLink(u, 1234); reason != "credentials" || p != nil {
		t.Error("malformed legacy credentials")
	}
	q.Set("publickey", dummyKey(2))
	q.Set("allowed-ips", "invalid")
	u.RawQuery = q.Encode()
	if p, reason := FromLink(u, 1234); reason != "wgOptions" || p != nil {
		t.Error("malformed legacy network options")
	}
}

func TestNoImplicitOptions(t *testing.T) {
	p, err := Parse("test", sample())
	if err != nil || len(p) != 8 || p["server"] != "wg.invalid" || p["ip"] != "192.0.2.1" || !reflect.DeepEqual(p["allowed-ips"], []string{"192.0.2.0/24"}) {
		t.Fatal("unrequested defaults or wider routes", err)
	}
	ipv6 := strings.NewReplacer("192.0.2.1/32", "2001:db8::1/128", "192.0.2.0/24", "::/0", "wg.invalid", "192.0.2.2").Replace(sample())
	p, err = Parse("test", ipv6+"PersistentKeepalive = off\n")
	if err != nil || p["ip"] != nil || p["ipv6"] != "2001:db8::1" || p["persistent-keepalive"] != uint64(0) {
		t.Fatal("IPv6 only peer or explicit off misread", err)
	}
}

func TestUnsafeFiles(t *testing.T) {
	for _, name := range []string{" ", "A\nB", "A\u202eB", "A\u2029B", "prefix " + dummyKey(1), dummyKey(3), strings.Repeat("x", 129)} {
		if p, err := Parse(name, sample()); err != errName || p != nil {
			t.Fatal("unsafe name")
		}
	}
	replace := func(from, to string) string { return strings.Replace(sample(), from, to, 1) }
	for errWant, examples := range map[error][]string{
		errFile: {
			sample() + "\x00", sample() + "\xff", sample() + "\r", "[Interface]\nnot-a-directive",
			sample() + strings.Repeat("#", MaxConfigBytes),
		},
		errSections: {
			"", "[Interface]", "[Peer]", sample() + "[Interface]", sample() + "[Peer]",
			withOptions("[Interface]"), sample() + "[Unknown]", "PostUp=private\n" + sample(),
		},
		errUnsupported: {
			withOptions("PostUp=not-executed"), withOptions("ListenPort=1111"),
			withOptions("publickey=" + dummyKey(3)), sample() + "privateKey=" + dummyKey(3), sample() + dummyKey(1) + "=hidden",
		},
		errDuplicate: {
			withOptions("address=2001:db8::1/128"), withOptions("Reserved=1,2,3") + "RESERVED=4,5,6",
			sample() + "ALLOWEDIPS=0.0.0.0/0", withOptions("I1=<b 0x11>\ni1=<b 0x22>"),
			withOptions("DNS=192.0.2.53,192.0.2.53"), replace("/24", "/24,192.0.2.0/24"),
		},
		errEmpty: {sample() + "PresharedKey=   # missing", withOptions("Jc="), withOptions("DNS=")},
		errCredentials: {
			sample() + "PresharedKey=bad", sample() + "PresharedKey=" + dummyKey(0),
			replace(dummyKey(1), dummyKey(0)), replace(dummyKey(2), dummyKey(0)), replace("PrivateKey = "+dummyKey(1), ""),
		},
		errOptions: {
			withOptions("MTU=575"), withOptions("MTU=9001"), withOptions("UDP=no"),
			sample() + "PersistentKeepalive=65536", sample() + "Reserved=0,0",
			sample() + "Reserved=0,0,256", sample() + "Reserved=-1,2,3",
			strings.Replace(withOptions("MTU=1279"), "/32", "/32,2001:db8::1/128", 1),
		},
		errNetwork: {
			withOptions("DNS=example.invalid"), withOptions("DNS=2001:db8::1"), withOptions("RemoteDNSResolve=true"),
			replace("/32", "/24"), replace("/32", "/32,192.0.2.2/32"), replace("192.0.2.1/32", "0.0.0.0/32"),
			replace("AllowedIPs = 192.0.2.0/24", ""), replace("192.0.2.0/24", "::/0"),
			replace("192.0.2.0/24", "192.0.2.1/24"), replace("192.0.2.0/24", "192.0.2.1"),
		},
	} {
		for i, raw := range examples {
			if p, err := Parse("test", raw); err != errWant || p != nil {
				t.Errorf("rejection %s case %d incorrect", errWant, i)
			}
		}
	}
	for _, bad := range []string{
		"host", "[]:1", "0.0.0.0:5", "[::]:1", "[192.0.2.2]:1234", "[example.invalid]:1",
		"host:0", "host:65536", "host:1/path", "192.0.2.999:99", "2001:db8::1:80",
		"[fe80::1%lo]:80", "-host:1", "user@host:2", "host..invalid:2",
	} {
		if p, err := Parse("test", strings.Replace(sample(), "wg.invalid:1234", bad, 1)); err != errEndpoint || p != nil {
			t.Errorf("malformed endpoint %s", bad)
		}
	}
}

func TestAWGProjection(t *testing.T) {
	const opts = `Jc=6
Jmin=10
Jmax=50
I1=<b 0x00ff>
Version=3
ContentPaddingAddition=0
RekeyAfterTime=116-131
RekeyTimeout=6-9
RejectAfterTime=171-196
KeepaliveTimeout=9-16
MaxHandshakeAttempts=18-26
RandomTrailers=true
DisableCookies=false`
	for raw, expected := range map[string]map[string]any{
		opts: {
			"jc": 6, "jmin": 10, "jmax": 50, "i1": "<b 0x00ff>", "version": 3,
			"content-padding-addition": "0-0", "rekey-after-time": "116-131", "rekey-timeout": "6-9",
			"reject-after-time": "171-196", "keepalive-timeout": "9-16", "max-handshake-attempts": "18-26",
			"random-trailers": true, "disable-cookies": false,
		},
		"Jc=0":                  {"jc": 0},
		"I1=<b 0x00>":           {"i1": "<b 0x00>"},
		"KeepaliveTimeout=9-16": {"keepalive-timeout": "9-16", "version": 3},
		"RandomTrailers=false":  {"random-trailers": false, "version": 3},
	} {
		p, err := Parse("test", withOptions(raw)+"PersistentKeepalive=25")
		if err != nil || !reflect.DeepEqual(p["amnezia-wg-option"], expected) || p["persistent-keepalive"] != uint64(25) {
			t.Error("incorrect AWG projection or keepalive collision", err)
		}
	}
}

func TestAWGNeverDowngraded(t *testing.T) {
	for want, opts := range map[error][]string{
		errUnsupportedAWG: {"S1=0", "s4=1", "H1=0-1", "h4=2", "I2=abc", "I5=abc", "I1=<b 0xa>", "I1=unverified", "HeaderProtectionKey=" + dummyKey(2), "Version=3.1", "Version=3", "Version=3\nJc=0"},
		errAWG:            {"Jc=1", "Jc=-1", "Jc=1\nJmin=0\nJmax=65508", "Jc=1\nJmin=1\nJmax=0", "RekeyTimeout=3-1", "KeepaliveTimeout=0-", "MaxHandshakeAttempts=2147483648", "DisableCookies=no"},
	} {
		for i, option := range opts {
			if p, err := Parse("test", withOptions(option)); err != want || p != nil {
				t.Errorf("AWG rejection %s case %d incorrect", want, i)
			}
		}
	}
}
