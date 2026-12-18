package nodewebsite

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"testing"
	"time"
)

// A successful page fetch alone cannot distinguish the old policy from the
// requested one. Keep the old worker alive and unable to process the reload.
func TestWebsiteReloadRequiresNewWorker(t *testing.T) {
	site, plan := nativeWebsite(t)
	public, err := site.port("test-public")
	if err != nil {
		t.Fatal(err)
	}
	backend, err := site.port("test-backend")
	if err != nil {
		t.Fatal(err)
	}
	plan.Sites = []Site{{Tag: "ws", Listen: "127.0.0.1", Port: public, Backend: backend, Mode: "ws", Path: "/ws", TLS12: true, TLS13: true}}
	if err := site.Apply(&plan); err != nil {
		t.Fatal(err)
	}
	original := site.command
	assertPublicPolicy(t, plan, true)
	initial := readChallenge(t, site)
	if err := original.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	defer original.Process.Signal(syscall.SIGCONT)

	plan.Sites[0].TLS12 = false
	if err := site.Apply(&plan); ErrorCode(err) != "node_website_nginx_not_ready" || site.Ready() {
		t.Fatal("an old worker acknowledged a stricter TLS policy", err)
	}
	assertPublicPolicy(t, plan, true)

	// The original site still serves traffic. A rollback must wait for its own
	// reload rather than reuse the cached digest or the old worker's response.
	plan.Sites[0].TLS12 = true
	resume := time.AfterFunc(500*time.Millisecond, func() { _ = original.Process.Signal(syscall.SIGCONT) })
	defer resume.Stop()
	if err := site.Apply(&plan); err != nil || !site.Ready() {
		t.Fatal("rollback failed", err)
	}
	if resume.Stop() || initial == readChallenge(t, site) {
		t.Fatal("rollback skipped confirmation")
	}
	assertPublicPolicy(t, plan, true)

	plan.Sites[0].TLS12 = false
	if err := site.Apply(&plan); err != nil || !site.Ready() || site.command != original {
		t.Fatal("healthy reload failed or replaced master", err)
	}
	assertPublicPolicy(t, plan, false)
	if err := site.Close(); err != nil {
		t.Fatal(err)
	}
	for _, port := range []uint16{plan.HTTP, plan.HTTPS, public} {
		requireReleasedWebsiteListener(t, port)
	}
}

func readChallenge(t *testing.T, site *Runtime) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(site.root, "nginx.conf"))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`\$http_x_sui_generation = "([A-Z2-7]+)"`).FindSubmatch(raw)
	if len(match) != 2 || len(match[1]) < 26 || bytes.Count(raw, match[1]) != 1 {
		t.Fatal("generation token must appear only in the private request check")
	}
	return string(match[1])
}

func assertPublicPolicy(t *testing.T, plan Plan, allow12 bool) {
	t.Helper()
	cert, err := os.ReadFile(plan.Settings.CertificatePath)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(cert) {
		t.Fatal("fixture certificate")
	}
	conf := fixtureTLSConfig(roots, plan.Settings.Domain)
	conf.MaxVersion = tls.VersionTLS12
	addr := websiteLoopback(plan.Sites[0].Port)
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp4", addr, conf)
	if conn != nil {
		conn.Close()
	}
	if (err == nil) != allow12 {
		t.Fatalf("expected TLS 1.2 allowed=%t, got %v", allow12, err)
	}
	conf.MinVersion, conf.MaxVersion = tls.VersionTLS13, tls.VersionTLS13
	transport := &http.Transport{TLSClientConfig: conf, DisableKeepAlives: true}
	response, err := (&http.Client{Transport: transport, Timeout: time.Second}).Get("https://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	page, err := io.ReadAll(response.Body)
	if err != nil || string(page) != ComingSoon || response.StatusCode != http.StatusOK || response.Header.Get("X-Sui-Generation") != "" {
		t.Fatal("public page should be unchanged", err)
	}
}
