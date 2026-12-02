package nodeagent

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alireza0/s-ui/nodecert"
)

func TestHTTP01PoolChangesReuseCertificateButExplicitRenewalStillIssues(t *testing.T) {
	factory, roots := resourceCertificateFactory(t)
	r, err := NewCertificateManager(7, "fixture", t.TempDir())
	requireNodeTestSuccess(t, err)
	defer r.Close()
	r.roots, r.httpAddress = roots, "127.0.0.1:0"
	r.lookup = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.1")}}, nil
	}
	var calls atomic.Int64
	r.issue = func(context.Context, string, string, string, string, string, *nodecert.HTTP01) (nodecert.Bundle, error) {
		return factory("node.example", int(calls.Add(1)), time.Now().Add(20*24*time.Hour)), nil
	}
	request := CertificateRequest{NodeID: 7, Epoch: "fixture", Revision: 1, Domain: "node.example", Method: "http01", ExpectedIP: "192.0.2.1", CA: "letsencrypt"}
	requireNodeTestSuccess(t, r.Configure(request))
	waitResource(t, func() bool { return r.Status().AppliedRevision == 1 })
	before := r.Status().Metadata.Digest
	request.Revision, request.ExpectedIPs = 2, []string{"192.0.2.1", "192.0.2.2"}
	requireNodeTestSuccess(t, r.Configure(request))
	waitResource(t, func() bool { return r.Status().AppliedRevision == 2 })
	if calls.Load() != 1 || r.Status().Metadata.Digest != before {
		t.Fatal("adding pool addresses reissued a valid certificate")
	}
	request.Revision, request.BindingGeneration = 3, 1
	requireNodeTestSuccess(t, r.Configure(request))
	waitResource(t, func() bool { return r.Status().AppliedRevision == 3 })
	if calls.Load() != 2 || r.Status().Metadata.Digest == before {
		t.Fatal("explicit certificate renewal was suppressed")
	}
}
