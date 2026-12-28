package nodes

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
)

func stubNodeDNS(t *testing.T, lookup func(context.Context, string) ([]net.IPAddr, error), refresh func(context.Context, string, string) bool) {
	t.Helper()
	oldLookup, oldRefresh := resourceLookupIP, refreshNodeDNS
	t.Cleanup(func() { resourceLookupIP, refreshNodeDNS = oldLookup, oldRefresh })
	resourceLookupIP, refreshNodeDNS = lookup, refresh
}

func TestManagedDNSRecoversAfterPositiveTTLExpires(t *testing.T) {
	db, node, _ := fixture(t)
	node.TemplateTargetVersion = 1
	requireNodeTestSuccess(t, db.Save(&node).Error)
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	cloud := newCloudFixture(t)
	profile := profileFixture(t, "token")
	saveResourceFixture(t, "domains", map[string]any{
		"node_id": 1, "mode": "managed", "profile_id": profile.Id, "zone_id": fixtureZone,
		"prefix": "fresh", "ip": "192.0.2.1", "certificate_mode": "provided",
	})
	const name = "fresh.example.com."
	cachedNegative := false
	refreshes := 0
	stubNodeDNS(t, func(_ context.Context, fqdn string) ([]net.IPAddr, error) {
		if fqdn != name {
			t.Fatalf("unexpected lookup %q", fqdn)
		}
		if cachedNegative {
			return nil, &net.DNSError{IsNotFound: true}
		}
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.1")}}, nil
	}, func(ctx context.Context, fqdn, kind string) bool {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 5*time.Second || fqdn != name || kind != "A" || !cachedNegative {
			t.Fatalf("unexpected refresh for %s %s", fqdn, kind)
		}
		cachedNegative = false
		refreshes++
		return true
	})
	requireNodeTestSuccess(t, ReconcileResources(t.Context(), 1))
	var before model.NodeDomainBinding
	requireNodeTestSuccess(t, db.First(&before, 1).Error)
	requireNodeTestSuccess(t, db.Model(&before).Update("checked_at", time.Now().Add(-2*dnsRecheckGrace).Unix()).Error)
	cachedNegative = true
	requireNodeTestSuccess(t, ReconcileResources(t.Context(), 1))
	var after model.NodeDomainBinding
	requireNodeTestSuccess(t, db.First(&after, 1).Error)
	if after.State != "ready" || after.LastError != "" || refreshes != 1 || cloud.Writes() != 1 {
		t.Fatalf("state=%s error=%q refreshes=%d provider writes=%d", after.State, after.LastError, refreshes, cloud.Writes())
	}
}

func TestManagedDNSRetryDoesNotBypassAddressValidation(t *testing.T) {
	expected := net.ParseIP("192.0.2.1")
	valid := net.IPAddr{IP: expected}
	foreign := net.IPAddr{IP: net.ParseIP("2001:db8::1")}
	missing := &net.DNSError{IsNotFound: true}
	for _, tc := range []struct {
		name                     string
		first                    []net.IPAddr
		firstErr                 error
		second                   []net.IPAddr
		secondErr                error
		unavailable              bool
		wantRefresh, wantLookups int
		wantError                string
	}{
		{name: "negative persists", firstErr: missing, secondErr: missing, wantRefresh: 1, wantLookups: 2, wantError: "dns_address_not_resolved"},
		{name: "empty after refresh", wantRefresh: 1, wantLookups: 2, wantError: "dns_address_not_resolved"},
		{name: "missing helper", firstErr: missing, unavailable: true, wantRefresh: 1, wantLookups: 1, wantError: "dns_address_not_resolved"},
		{name: "wrong AAAA", first: []net.IPAddr{valid, foreign}, wantLookups: 1, wantError: "dns_address_mismatch"},
		{name: "wrong AAAA after refresh", second: []net.IPAddr{valid, foreign}, wantRefresh: 1, wantLookups: 2, wantError: "dns_address_mismatch"},
		{name: "timeout", firstErr: &net.DNSError{IsTimeout: true}, wantLookups: 1, wantError: "dns_lookup_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookups, refreshes := 0, 0
			stubNodeDNS(t, func(context.Context, string) ([]net.IPAddr, error) {
				lookups++
				if lookups == 1 {
					return tc.first, tc.firstErr
				}
				return tc.second, tc.secondErr
			}, func(context.Context, string, string) bool {
				refreshes++
				return !tc.unavailable
			})
			domain := model.NodeDomainBinding{Mode: "managed", FQDN: "new.example.com", ExpectedIP: expected.String()}
			err := verifyResolvedAddresses(t.Context(), domain, expected.Equal)
			if err == nil || err.Error() != tc.wantError || refreshes != tc.wantRefresh || lookups != tc.wantLookups {
				t.Fatalf("err=%v refreshes=%d lookups=%d", err, refreshes, lookups)
			}
		})
	}
}

func TestManagedPoolDNSRefreshChecksMembership(t *testing.T) {
	db, node, _ := fixture(t)
	domain := model.NodeDomainBinding{Mode: "managed", FQDN: "pool.example.com", AppliedFQDN: "pool.example.com", ExpectedIP: "192.0.2.1", Generation: 1}
	requireNodeTestSuccess(t, db.Create(&model.NodeAddressPool{NodeId: node.Id, DomainGeneration: domain.Generation, ManagementGeneration: node.ManagementGeneration}).Error)
	requireNodeTestSuccess(t, db.Create(&model.NodeAddress{NodeId: node.Id, IP: "192.0.2.2"}).Error)
	for _, ip := range []string{"192.0.2.2", "192.0.2.99"} {
		refreshed := false
		stubNodeDNS(t, func(context.Context, string) ([]net.IPAddr, error) {
			if !refreshed {
				return nil, nil
			}
			return []net.IPAddr{{IP: net.ParseIP(ip)}}, nil
		}, func(context.Context, string, string) bool {
			refreshed = true
			return true
		})
		err := verifyNodeDomainAddress(t.Context(), node, domain)
		if ip == "192.0.2.2" {
			requireNodeTestSuccess(t, err)
		} else if err == nil || err.Error() != "dns_address_mismatch" {
			t.Fatalf("foreign answer after refresh: %v", err)
		}
	}
}

func TestNodeDNSRefreshScope(t *testing.T) {
	expected := net.ParseIP("2001:db8::1")
	domain := model.NodeDomainBinding{Mode: "manual", FQDN: "v6.example.com.", ExpectedIP: expected.String()}
	var refreshed string
	stubNodeDNS(t, func(context.Context, string) ([]net.IPAddr, error) {
		if refreshed == "" {
			return nil, &net.DNSError{IsNotFound: true}
		}
		return []net.IPAddr{{IP: expected}}, nil
	}, func(_ context.Context, name, kind string) bool {
		refreshed = name + " " + kind
		return true
	})
	if err := verifyResolvedAddresses(t.Context(), domain, expected.Equal); err != errDNSAddressNotResolved || refreshed != "" {
		t.Fatalf("manual DNS: %v, refresh %q", err, refreshed)
	}
	domain.Mode = "managed"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := verifyResolvedAddresses(ctx, domain, expected.Equal); err != context.Canceled || refreshed != "" {
		t.Fatalf("canceled DNS: %v, refresh %q", err, refreshed)
	}
	requireNodeTestSuccess(t, verifyResolvedAddresses(t.Context(), domain, expected.Equal))
	if refreshed != "v6.example.com. AAAA" {
		t.Fatalf("unexpected refresh %q", refreshed)
	}
}
