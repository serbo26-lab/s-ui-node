package nodes

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodecert"
	"github.com/mholt/acmez/v3/acme"
)

func TestPanelDNSAddresses(t *testing.T) {
	r := PanelRequest{Domain: "example.com"}
	rows, err := panelAddresses(r)
	if err != nil || len(rows) != 0 {
		t.Fatal("empty labels must not create records")
	}
	r.Panel = "panel"
	r.Subscription = "panel"
	r.IP = "192.0.2.1"
	rows, err = panelAddresses(r)
	if err != nil || len(rows) != 1 || rows[0].Name != "panel.example.com" {
		t.Fatal(rows, err)
	}
	for _, label := range []string{"a.b", "-bad", "../escape", "*"} {
		r.Panel = label
		if _, err = panelAddresses(r); err == nil {
			t.Fatal(label)
		}
	}
	if panelDomain("../example.com") {
		t.Fatal("invalid domain")
	}
}

func TestPanelDNSIsolation(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	cloud := newCloudFixture(t)
	secret, err := sealSecret(`{"Id":1,"AuthType":"token","Value":"fixture"}`)
	requireNodeTestSuccess(t, err)
	zones, err := json.Marshal([]DNSZone{{Id: fixtureZone, Name: "example.com"}})
	requireNodeTestSuccess(t, err)
	profile := model.NodeDNSProfile{Id: 1, AuthType: "token", Secret: secret, Zones: zones}
	s := panelSolver{resourceDNSSolver: resourceDNSSolver{profile: profile, zone: fixtureZone}}
	cloud.Put(resourceRecord{Id: "other", Type: "A", Name: "sub.example.com", Content: "192.0.2.2"})
	rows, err := panelAddresses(PanelRequest{Domain: "example.com", Panel: "admin", Subscription: "sub", IP: "192.0.2.1"})
	requireNodeTestSuccess(t, err)
	ctx := context.Background()
	if s.addresses(ctx, rows) == nil || cloud.Writes() != 0 {
		t.Fatal("existing record changed")
	}
	a := acme.Challenge{Token: "first", KeyAuthorization: "a"}
	a.Identifier.Value = "example.com"
	b := a
	b.Token = "second"
	b.KeyAuthorization = "b"
	requireNodeTestSuccess(t, s.Present(ctx, a))
	requireNodeTestSuccess(t, s.Present(ctx, b))
	if s.created[a.Token].Id == s.created[b.Token].Id {
		t.Fatal("replaced TXT record")
	}
	requireNodeTestSuccess(t, s.CleanUp(ctx, a))
	requireNodeTestSuccess(t, s.CleanUp(ctx, b))
}

func TestPanelCertificateSwitch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux directory symlink replacement")
	}
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	p := PanelCertificate{Domain: "example.com"}
	for _, version := range []string{"first", "second"} {
		dir := filepath.Join(panelRoot(), version)
		requireNodeTestSuccess(t, os.MkdirAll(dir, 0700))
		for _, name := range []string{"cert.pem", "key.pem"} {
			requireNodeTestSuccess(t, os.WriteFile(filepath.Join(dir, name), []byte(version), 0600))
		}
		err := p.publish(nodecert.Metadata{CertificatePath: version + "/cert.pem", KeyPath: version + "/key.pem", NotBefore: 100, NotAfter: 400})
		requireNodeTestSuccess(t, err)
		if p.Next != 300 {
			t.Fatal(p.Next)
		}
		for _, name := range []string{p.Cert, p.Key} {
			data, err := os.ReadFile(name)
			if err != nil || string(data) != version {
				t.Fatal(name, err)
			}
		}
	}
	p.Attempt = time.Now().Unix()
	if p.change(context.Background(), PanelRequest{Action: "renew"}) == nil {
		t.Fatal("duplicate renewal")
	}
}

func TestPanelCertificateState(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	requireNodeTestSuccess(t, os.MkdirAll(panelRoot(), 0700))
	for _, name := range []string{"../example.com", `..\example.com`, "example.com/other"} {
		if _, err := readPanel(name); err != errPanelState {
			t.Fatalf("invalid domain %q: %v", name, err)
		}
	}
	p := PanelCertificate{Domain: "example.com", Profile: 1, Zone: "0123456789abcdef0123456789abcdef"}
	data, err := json.Marshal(p)
	requireNodeTestSuccess(t, err)
	file := filepath.Join(panelRoot(), p.Domain+".json")
	requireNodeTestSuccess(t, os.WriteFile(file, data, 0600))
	got, err := readPanel(p.Domain)
	requireNodeTestSuccess(t, err)
	if got != p {
		t.Fatal("certificate state changed")
	}
	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "state.json")
		requireNodeTestSuccess(t, os.WriteFile(outside, data, 0600))
		requireNodeTestSuccess(t, os.Remove(file))
		requireNodeTestSuccess(t, os.Symlink(outside, file))
		if _, err := readPanel(p.Domain); err == nil {
			t.Fatal("read outside certificate directory")
		}
	}
}
