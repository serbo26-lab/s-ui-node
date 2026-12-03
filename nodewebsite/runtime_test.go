package nodewebsite

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func nativeWebsite(t *testing.T) (*Runtime, Plan) {
	t.Helper()
	if _, err := nginxBinary(); err != nil {
		if os.Getenv("SUI_REQUIRE_NGINX_TEST") != "" {
			t.Fatal(err)
		}
		t.Skip("nginx is not installed")
	}
	root := t.TempDir()
	runtime := NewRuntime(root)
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	httpPort, err := runtime.port("website-http")
	if err != nil {
		t.Fatal(err)
	}
	httpsPort, err := runtime.port("website-https")
	if err != nil {
		t.Fatal(err)
	}
	settings := Settings{Domain: "node.example.com", CertificatePath: filepath.Join(root, "cert.pem"), KeyPath: filepath.Join(root, "key.pem")}
	writeFixtureCertificate(t, settings)
	return runtime, Plan{Settings: settings, HTTP: httpPort, HTTPS: httpsPort}
}

func writeFixtureCertificate(t *testing.T, settings Settings) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: settings.Domain},
		DNSNames: []string{settings.Domain}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for path, block := range map[string]*pem.Block{settings.CertificatePath: {Type: "CERTIFICATE", Bytes: cert}, settings.KeyPath: {Type: "PRIVATE KEY", Bytes: private}} {
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRuntimeServesAndRenewsWebsiteWithoutReplacingMaster(t *testing.T) {
	runtime, plan := nativeWebsite(t)
	if err := runtime.Apply(&plan); err != nil {
		t.Fatal(err)
	}
	master := runtime.command
	config, err := os.Stat(filepath.Join(runtime.root, "nginx.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Apply(&plan); err != nil {
		t.Fatal(err)
	}
	unchanged, err := os.Stat(filepath.Join(runtime.root, "nginx.conf"))
	if err != nil || runtime.command != master || !os.SameFile(config, unchanged) {
		t.Fatal("an unchanged apply restarted or rewrote nginx", err)
	}
	writeFixtureCertificate(t, plan.Settings)
	if err := runtime.Apply(&plan); err != nil {
		t.Fatal("certificate renewal was not observed over TLS", err)
	}
	if runtime.command != master || !runtime.Ready() {
		t.Fatal("certificate rotation replaced the nginx master")
	}
	if err := runtime.Apply(nil); err != nil {
		t.Fatal(err)
	}
	if runtime.command != nil || !runtime.Ready() {
		t.Fatal("disabled website retained its child process")
	}
}

func TestRuntimeRecoversAfterMasterIsKilled(t *testing.T) {
	runtime, plan := nativeWebsite(t)
	if err := runtime.Apply(&plan); err != nil {
		t.Fatal(err)
	}
	master := runtime.command
	if err := master.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for runtime.Ready() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if runtime.Ready() {
		t.Fatal("dead nginx master still reported ready")
	}
	if err := runtime.Apply(&plan); err != nil {
		t.Fatal("orphaned workers prevented website recovery", err)
	}
	if !runtime.Ready() || runtime.command == master {
		t.Fatal("website did not recover a new master")
	}
}

func TestRuntimeProxyReplacesSpoofedSourceHeaders(t *testing.T) {
	runtime, plan := nativeWebsite(t)
	observed := make(chan http.Header, 1)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observed <- r.Header.Clone()
		_, _ = io.WriteString(w, "ok")
	}))
	defer backend.Close()
	backendPort := uint16(backend.Listener.Addr().(*net.TCPAddr).Port)
	publicPort, err := runtime.port("public-fixture")
	if err != nil {
		t.Fatal(err)
	}
	plan.Sites = []Site{{Listen: "127.0.0.1", Port: publicPort, Backend: backendPort, Path: "/connect", Mode: "ws"}}
	if err := runtime.Apply(&plan); err != nil {
		t.Fatal(err)
	}
	certificate, err := os.ReadFile(plan.Settings.CertificatePath)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certificate)
	transport := &http.Transport{TLSClientConfig: fixtureTLSConfig(roots, plan.Settings.Domain)}
	defer transport.CloseIdleConnections()
	request, err := http.NewRequest(http.MethodGet, "https://"+net.JoinHostPort("127.0.0.1", strconv.Itoa(int(publicPort)))+"/connect", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Forwarded-For", "192.0.2.77")
	request.Header.Set("X-Real-IP", "192.0.2.77")
	request.Header.Set("Forwarded", "for=192.0.2.77")
	response, err := (&http.Client{Transport: transport, Timeout: 3 * time.Second}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil || string(body) != "ok" || response.StatusCode != http.StatusOK {
		t.Fatal("proxy request failed", response.Status, readErr)
	}
	select {
	case headers := <-observed:
		if headers.Get("X-Forwarded-For") != "127.0.0.1" || headers.Get("X-Real-IP") != "127.0.0.1" || headers.Get("Forwarded") != "" {
			t.Fatal("an external client controlled the forwarded source", headers)
		}
	case <-time.After(time.Second):
		t.Fatal("private backend did not receive the request")
	}
}

func fixtureTLSConfig(roots *x509.CertPool, domain string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: domain}
}

func TestDisableClosesActiveProxyAndOwnedWorkers(t *testing.T) {
	runtime, plan := nativeWebsite(t)
	accepted, release := make(chan struct{}), make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "active")
		w.(http.Flusher).Flush()
		close(accepted)
		<-release
	}))
	defer backend.Close()
	defer close(release)
	publicPort, err := runtime.port("public-fixture")
	if err != nil {
		t.Fatal(err)
	}
	plan.Sites = []Site{{Listen: "127.0.0.1", Port: publicPort, Backend: uint16(backend.Listener.Addr().(*net.TCPAddr).Port), Path: "/connect", Mode: "ws"}}
	if err := runtime.Apply(&plan); err != nil {
		t.Fatal(err)
	}
	transport, err := websiteTransport(plan.Settings)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.CloseIdleConnections()
	response, err := (&http.Client{Transport: transport, Timeout: 12 * time.Second}).Get("https://127.0.0.1:" + strconv.Itoa(int(publicPort)) + "/connect")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	<-accepted
	if err := runtime.Apply(nil); err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, response.Body); close(closed) }()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("a website worker survived disabling the website")
	}
}
