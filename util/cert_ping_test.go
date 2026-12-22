package util

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strconv"
	"testing"
	"time"
)

// tlsServerWith starts a TLS listener presenting one self-signed certificate,
// with exactly the subject alternative names given.
func tlsServerWith(t *testing.T, dnsNames []string) (host, port string) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     dnsNames,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				if tc, ok := conn.(*tls.Conn); ok {
					_ = tc.Handshake()
				}
				time.Sleep(50 * time.Millisecond)
				conn.Close()
			}()
		}
	}()

	host, port, err = net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

// The loop picks the first certificate carrying a SAN and leaves leaf nil when
// none does. Reading through it took the whole panel down, from a form field
// an admin types a hostname into.
func TestGetTlsPingWithoutSubjectAltNames(t *testing.T) {
	host, port := tlsServerWith(t, nil)

	_, err := GetTlsPing(host, port)
	if err == nil {
		t.Fatal("a certificate with no SAN was accepted; expected an error")
	}
}

func TestGetTlsPingReturnsTheLeafHash(t *testing.T) {
	host, port := tlsServerWith(t, []string{"example.test"})

	got, err := GetTlsPing(host, port)
	if err != nil {
		t.Fatalf("GetTlsPing: %v", err)
	}
	m, ok := got.(map[string]string)
	if !ok {
		t.Fatalf("result is %T, want map[string]string", got)
	}
	if m["leafHash"] == "" {
		t.Error("leafHash is empty")
	}
}

func TestGetTlsPingRejectsAnEmptyDomain(t *testing.T) {
	if _, err := GetTlsPing("", "443"); err == nil {
		t.Error("an empty domain was accepted")
	}
}

func TestGetTlsPingRejectsInvalidPorts(t *testing.T) {
	for _, port := range []string{"0", "-1", "65536", "not-a-service"} {
		t.Run(port, func(t *testing.T) {
			if _, err := GetTlsPing("127.0.0.1", port); err == nil {
				t.Fatal("invalid port was accepted")
			}
		})
	}
}

func TestGetTlsPingBoundsAStalledHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	closed := make(chan struct{})
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		defer close(closed)
		data := make([]byte, 4096)
		for {
			if _, err := conn.Read(data); err != nil {
				return
			}
		}
	}()
	host, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if _, err := GetTlsPing(host, port); err == nil {
		t.Fatal("a stalled TLS peer was accepted")
	}
	if time.Since(started) > 15*time.Second {
		t.Fatal("TLS handshake exceeded its deadline")
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("the timed-out TLS connection was not closed")
	}
}

// A server that takes the connection and never answers the ClientHello used
// to hold GetTlsPing, and the panel request behind it, for as long as it kept
// quiet.
func TestGetTlsPingGivesUpOnASilentServer(t *testing.T) {
	previous := tlsPingTimeout
	tlsPingTimeout = 200 * time.Millisecond
	t.Cleanup(func() { tlsPingTimeout = previous })

	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	go func() {
		for {
			conn, err := silent.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
		}
	}()

	done := make(chan error, 1)
	go func() {
		_, err := GetTlsPing("127.0.0.1", strconv.Itoa(silent.Addr().(*net.TCPAddr).Port))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a server that said nothing was taken for a TLS server")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("GetTlsPing is still waiting on a silent server")
	}
}
