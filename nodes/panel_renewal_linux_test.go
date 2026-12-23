package nodes

import (
	"context"
	"testing"
	"time"
)

func TestPanelRenewalAfterRestart(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	fixture(t)
	now := time.Now().Unix()
	// The old DNS profile no longer exists. No network request can be made.
	p := PanelCertificate{Domain: "renew.test", Zone: fixtureZone, Profile: 99, Auto: true, Cert: "old.pem", Key: "old.key", Expires: now + 3600, Next: now - 1}
	requireNodeTestSuccess(t, p.save())
	read := func() PanelCertificate {
		t.Helper()
		got, err := readPanel(p.Domain)
		requireNodeTestSuccess(t, err)
		return got
	}
	run := func() PanelCertificate {
		t.Helper()
		processPanelCertificates(t.Context())
		return read()
	}
	r := PanelRequest{Domain: p.Domain, Zone: p.Zone, Profile: p.Profile, Action: "disable"}
	requireNodeTestSuccess(t, PanelOperation(t.Context(), r))
	if got := run(); got.Auto || got.Attempt != 0 || activePanelZone(p.Profile, p.Zone) {
		t.Fatal("disabled certificate renewed or locked its profile")
	}
	r.Action = "renew"
	requireNodeTestSuccess(t, PanelOperation(t.Context(), r))
	if !activePanelZone(p.Profile, p.Zone) || PanelOperation(t.Context(), r) == nil {
		t.Fatal("pending renewal was not exclusive")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	processPanelCertificates(ctx)
	if !read().Pending {
		t.Fatal("shutdown discarded queued renewal")
	}
	got := run()
	if got.Pending || got.Auto || got.Failure != "dns" || got.Cert != p.Cert || got.Key != p.Key || got.Expires != p.Expires {
		t.Fatal("failed manual renewal changed active certificate")
	}
	if PanelOperation(t.Context(), r) == nil {
		t.Fatal("renewal cooldown bypassed")
	}
	p.Pending = true
	p.Attempt = now
	requireNodeTestSuccess(t, p.save())
	if run() != p {
		t.Fatal("interrupted order retried too early")
	}
	p.Attempt = now - 301
	requireNodeTestSuccess(t, p.save())
	retry := run()
	if retry.Pending || retry.Failure != "dns" || retry.Next-retry.Attempt != 21600 || run() != retry {
		t.Fatal("interrupted renewal did not back off")
	}
	retry.Next = now - 1
	requireNodeTestSuccess(t, retry.save())
	if run().Next <= now {
		t.Fatal("due automatic renewal was skipped")
	}
}
