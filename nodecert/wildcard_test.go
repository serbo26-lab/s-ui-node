package nodecert

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mholt/acmez/v3/acme"
)

// Both authorizations use the same TXT name. Each challenge owns its proof.
type dnsProof struct {
	mu       sync.Mutex
	records  map[string]string
	verified map[string]bool
}

func (d *dnsProof) Present(_ context.Context, c acme.Challenge) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.records[c.Token] = c.KeyAuthorization
	return nil
}

func (d *dnsProof) CleanUp(_ context.Context, c acme.Challenge) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.records, c.Token)
	return nil
}

func (d *dnsProof) respond(t *testing.T, f *pinnedACMEFixture, w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	token := strings.TrimPrefix(r.URL.Path, "/dns/")
	token, check := strings.CutSuffix(token, "/check")
	if check {
		if !strings.HasPrefix(d.records[token], token+".") {
			t.Error("missing DNS proof")
		}
		d.verified[token] = true
		f.authorized.Store(d.verified["base"] && d.verified["wildcard"])
	}
	status := "pending"
	if d.verified[token] {
		status = "valid"
	}
	challenge := map[string]string{"type": "dns-01", "token": token, "url": f.server.URL + "/dns/" + token + "/check", "status": status}
	if check {
		json.NewEncoder(w).Encode(challenge)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"identifier": map[string]string{"type": "dns", "value": "zone.test"}, "status": status, "wildcard": token == "wildcard", "challenges": []map[string]string{challenge}})
}

func TestWildcardOrder(t *testing.T) {
	f := newTestAuthority(t)
	f.dns = &dnsProof{records: map[string]string{}, verified: map[string]bool{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.handle(t, w, r) }))
	f.server = server
	defer server.Close()
	client := &acme.Client{Directory: server.URL + "/directory", HTTPClient: server.Client(), PollInterval: time.Millisecond}
	key, err := NewAccountKey()
	requireNodeTestSuccess(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	bundle, err := issue(ctx, client, "", key, []string{"zone.test", "*.zone.test"}, "dns-01", f.dns)
	requireNodeTestSuccess(t, err)
	leaf, err := LeafPEM(bundle)
	requireNodeTestSuccess(t, err)
	for _, host := range []string{"zone.test", "panel.zone.test", "sub.zone.test"} {
		requireNodeTestSuccess(t, leaf.VerifyHostname(host))
	}
	if !f.authorized.Load() || len(f.dns.records) != 0 || leaf.VerifyHostname("nested.sub.zone.test") == nil {
		t.Fatal("unexpected wildcard scope or DNS cleanup")
	}
}
