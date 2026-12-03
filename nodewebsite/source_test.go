package nodewebsite

import (
	"net/netip"
	"testing"
)

func TestForwardedSourceIsLimitedToManagedBackend(t *testing.T) {
	var sources Sources
	sources.SetPlan(&Plan{Sites: []Site{{Backend: 12345}}})
	for _, test := range []struct {
		name, peer, local string
		headers           []string
		managed           bool
		want              string
	}{
		{"managed", "127.0.0.1", "127.0.0.1:12345", []string{"192.0.2.77"}, true, "192.0.2.77"},
		{"ipv6", "127.0.0.1", "127.0.0.1:12345", []string{"2001:db8::77"}, true, "2001:db8::77"},
		{"other listener", "127.0.0.1", "127.0.0.1:12346", []string{"192.0.2.77"}, false, ""},
		{"external peer", "192.0.2.1", "127.0.0.1:12345", []string{"192.0.2.77"}, false, ""},
		{"public listener", "127.0.0.1", "192.0.2.1:12345", []string{"192.0.2.77"}, false, ""},
		{"missing", "127.0.0.1", "127.0.0.1:12345", nil, true, ""},
		{"spoofed chain", "127.0.0.1", "127.0.0.1:12345", []string{"192.0.2.1, 192.0.2.77"}, true, ""},
		{"duplicate", "127.0.0.1", "127.0.0.1:12345", []string{"192.0.2.1", "192.0.2.77"}, true, ""},
		{"unspecified", "127.0.0.1", "127.0.0.1:12345", []string{"0.0.0.0"}, true, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			address, managed := sources.Forwarded(netip.MustParseAddr(test.peer), netip.MustParseAddrPort(test.local), test.headers)
			var want netip.Addr
			if test.want != "" {
				want = netip.MustParseAddr(test.want)
			}
			if managed != test.managed || address != want {
				t.Fatalf("source %v, managed %v", address, managed)
			}
		})
	}
	sources.SetPlan(nil)
	if _, managed := sources.Forwarded(netip.MustParseAddr("127.0.0.1"), netip.MustParseAddrPort("127.0.0.1:12345"), []string{"192.0.2.77"}); managed {
		t.Fatal("disabled website retained listener trust")
	}
}
