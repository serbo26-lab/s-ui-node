package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShadowrocketRules(t *testing.T) {
	raw := "\ufeff[General]\r\ndns-server = https://dns.invalid/query#no-h3\r\n  UpdAte-url  =  https://old.invalid/a#hash \t ; keep\r\n[Rule]\r\nFINAL,PROXY\r\n[Other]\r\nupdate-url = leave\r\n\r\n"
	got, err := RenderShadowrocketRules(raw, "https://rules.invalid/current")
	if err != nil || got != strings.Replace(raw, "https://old.invalid/a#hash", "https://rules.invalid/current", 1) {
		t.Fatal("unrelated template bytes changed", err)
	}
	for _, text := range []string{"", "[Rule]\nFINAL,PROXY\n", "[Unknown]\nupdate-url = a\n", "# update-url = b\n[General]\n; update-url = ignored"} {
		if got, err := RenderShadowrocketRules(text, "test"); got != text || err != nil {
			t.Fatal("absent directive changed")
		}
	}
	for _, text := range []string{raw + "[general]\nUPDATE-url=x", "[General]\nupdate-url =  # empty", "a\x00", strings.Repeat("a", 512<<10+1)} {
		if _, err := RenderShadowrocketRules(text, ""); err == nil {
			t.Fatal("accepted invalid template")
		}
	}
	patch, _ := json.Marshal(map[string]string{"subShadowrocketConf": raw, "subPath": "/test/"})
	if string(redactShadowrocketSettings(patch)) != `{"subPath":"/test/"}` {
		t.Fatal("settings history leaked template")
	}
}

func TestShadowrocketOrigin(t *testing.T) {
	for _, tc := range []struct{ explicit, domain, ip, want string }{
		{"", "sub.test", "", "http://sub.test:2345/lab/"},
		{"", "", "2001:db8::11", "http://[2001:db8::11]:2345/lab/"},
		{"", "", "192.0.2.1", "http://192.0.2.1:2345/lab/"},
		{"https://proxy.invalid:/", "other.invalid", "", ""},
		{"https://[2001:db8::1]:/edge", "", "", ""},
		{"https://[2001:db8::1]:8443/a:/b", "", "", "https://[2001:db8::1]:8443/a:/b/"},
		{"https://srv.invalid/path", "elsewhere.invalid", "", "https://srv.invalid/path/"},
		{"", "", "", ""}, {"", "", "127.0.0.1", ""}, {"", "", "10.0.0.1", ""}, {"", "", "100.64.0.1", ""}, {"https://2001:db8::1/", "", "", ""}, {"", "", "::", ""},
		{"https://u@bad.invalid/x", "", "", ""}, {"https://[::]/", "", "", ""}, {"file:///tmp/", "", "", ""},
		{"https://scope.invalid/?value=1", "", "", ""}, {"", "bad.invalid/x", "", ""},
	} {
		got, err := shadowrocketBase(map[string]string{"subURI": tc.explicit, "subDomain": tc.domain, "subShadowrocketIP": tc.ip, "subListen": "192.0.2.40", "subPort": "2345", "subPath": "/lab/"})
		if got != tc.want || (tc.want == "") != (err != nil) {
			t.Errorf("unexpected base %q %v", got, err)
		}
	}
}

func TestShadowrocketCertificateIdentity(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"list.invalid"}, IPAddresses: []net.IP{net.ParseIP("192.0.2.1")}, NotBefore: time.Now().Add(-1 * time.Minute), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, &cert, &cert, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "synthetic.pem")
	if err := os.WriteFile(filename, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"subCertFile": filename, "subKeyFile": "present", "subPort": "443", "subDomain": "list.invalid", "subPath": "/feeds/"}
	if got, e := shadowrocketBase(values); e != nil || got != "https://list.invalid/feeds/" {
		t.Fatal("DNS SAN", e)
	}
	values["subDomain"] = ""
	values["subShadowrocketIP"] = "192.0.2.1"
	if got, e := shadowrocketBase(values); e != nil || got != "https://192.0.2.1/feeds/" {
		t.Fatal("IP SAN", e)
	}
	values["subShadowrocketIP"] = "192.0.2.2"
	if _, e := shadowrocketBase(values); !errors.Is(e, ErrShadowrocketCert) {
		t.Fatal("wrong IP accepted")
	}
	values["subDomain"] = "list.invalid:443"
	if _, e := shadowrocketBase(values); !errors.Is(e, ErrShadowrocketAddress) {
		t.Fatal("port in domain accepted")
	}
}
