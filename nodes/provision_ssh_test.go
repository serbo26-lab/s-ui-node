package nodes

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"golang.org/x/crypto/ssh"
)

func testSSHServer(t *testing.T, address string, authentications *atomic.Int32, additional ...ssh.Signer) (string, func()) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		authentications.Add(1)
		if string(password) != "bootstrap-secret" {
			return nil, errors.New("wrong password")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	for _, key := range additional {
		config.AddHostKey(key)
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				server, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					conn.Close()
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(requests)
				for channel := range channels {
					channel.Reject(ssh.Prohibited, "test server")
				}
			}()
		}
	}()
	return listener.Addr().String(), func() { listener.Close() }
}

func TestProvisionSSHHostChangeRequiresExplicitRecovery(t *testing.T) {
	var authentications atomic.Int32
	address, stop := testSSHServer(t, "127.0.0.1:0", &authentications)
	host, rawport, _ := net.SplitHostPort(address)
	port, _ := strconv.Atoi(rawport)
	install := model.NodeInstallation{IP: host, SSHPort: port, SSHUser: "root"}
	confirmed, err := ProbeSSHHostKey(context.Background(), SSHHostKeyRequest{IP: host, Port: port})
	if err != nil || confirmed.Fingerprint == "" || authentications.Load() != 0 {
		stop()
		t.Fatal("host-key discovery attempted authentication", err)
	}
	if _, err := connectSSH(context.Background(), &install, "bootstrap-secret"); err == nil || authentications.Load() != 0 {
		stop()
		t.Fatal("unconfirmed host reached authentication")
	}
	install.HostKey = confirmed.Key
	client, err := connectSSH(context.Background(), &install, "bootstrap-secret")
	if err != nil {
		stop()
		t.Fatal(err)
	}
	client.Close()
	old := install.HostKey
	stop()
	authentications.Store(0)
	_, stop = testSSHServer(t, address, &authentications)
	defer stop()
	if client, err = connectSSH(context.Background(), &install, "bootstrap-secret"); err == nil {
		client.Close()
		t.Fatal("changed host key accepted")
	}
	if authentications.Load() != 0 {
		t.Fatal("changed host received the password")
	}
	if install.HostKey != old {
		t.Fatal("failed verification overwrote pinned key")
	}
	confirmed, err = ProbeSSHHostKey(context.Background(), SSHHostKeyRequest{IP: host, Port: port})
	if err != nil || authentications.Load() != 0 {
		t.Fatal("recovery probe attempted authentication", err)
	}
	install.HostKey = confirmed.Key
	client, err = connectSSH(context.Background(), &install, "bootstrap-secret")
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	if install.HostKey == old || sshFingerprint(install.HostKey) == "" {
		t.Fatal("explicit recovery did not pin the new key")
	}
}

func TestSSHHostKeyRejectsExtraKeysAndAuthorizedOptions(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	for _, invalid := range []string{"", "invalid", key + "\n" + key, "restrict " + key, strings.Repeat("x", 4097)} {
		if _, err := canonicalSSHHostKey(invalid); err == nil {
			t.Fatal("invalid host pin accepted")
		}
	}
	if canonical, err := canonicalSSHHostKey(key + " fixture-comment"); err != nil || canonical != key {
		t.Fatal("public key was not canonicalized", err)
	}
}

func TestProvisionSSHNegotiatesTheConfirmedRSAKey(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	var authentications atomic.Int32
	address, stop := testSSHServer(t, "127.0.0.1:0", &authentications, signer)
	defer stop()
	host, rawport, _ := net.SplitHostPort(address)
	port, _ := strconv.Atoi(rawport)
	installation := model.NodeInstallation{IP: host, SSHPort: port, SSHUser: "root", HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))}
	client, err := connectSSH(t.Context(), &installation, "bootstrap-secret")
	if err != nil {
		t.Fatal("a confirmed key was not negotiated alongside another host key", err)
	}
	client.Close()
	if authentications.Load() != 1 {
		t.Fatal("confirmed host did not authenticate")
	}
	for _, algorithm := range sshHostKeyAlgorithms(signer.PublicKey()) {
		if algorithm == ssh.KeyAlgoRSA {
			t.Fatal("RSA pin enabled SHA-1 signatures")
		}
	}
}
