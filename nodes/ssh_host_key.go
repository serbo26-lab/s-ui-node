package nodes

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

type SSHHostKeyRequest struct {
	IP   string `json:"ip"`
	Port int    `json:"ssh_port"`
}

type SSHHostKey struct {
	Key         string `json:"key"`
	Fingerprint string `json:"fingerprint"`
	Algorithm   string `json:"algorithm"`
}

var errSSHHostKeyObserved = errors.New("SSH host key observed")

// Host key discovery stops during key exchange, before user authentication.
func ProbeSSHHostKey(ctx context.Context, request SSHHostKeyRequest) (SSHHostKey, error) {
	var result SSHHostKey
	ip := net.ParseIP(strings.TrimSpace(request.IP))
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		return result, errors.New("invalid_node_ip")
	}
	if request.Port == 0 {
		request.Port = 22
	}
	if request.Port < 1 || request.Port > 65535 {
		return result, errors.New("invalid_ssh_access")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	address := net.JoinHostPort(ip.String(), strconv.Itoa(request.Port))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return result, errors.New("ssh_unreachable")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	config := &ssh.ClientConfig{User: "host-key-probe", HostKeyAlgorithms: ssh.SupportedAlgorithms().HostKeys, HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		result = SSHHostKey{Key: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), Fingerprint: ssh.FingerprintSHA256(key), Algorithm: key.Type()}
		return errSSHHostKeyObserved
	}}
	_, _, _, err = ssh.NewClientConn(conn, address, config)
	if result.Key == "" || !errors.Is(err, errSSHHostKeyObserved) {
		return SSHHostKey{}, errors.New("ssh_host_key_unavailable")
	}
	return result, nil
}

func canonicalSSHHostKey(value string) (string, error) {
	if len(value) > 4096 {
		return "", errors.New("invalid_ssh_host_key")
	}
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(value))
	if err != nil || len(options) != 0 || len(strings.TrimSpace(string(rest))) != 0 {
		return "", errors.New("invalid_ssh_host_key")
	}
	if len(sshHostKeyAlgorithms(key)) == 0 {
		return "", errors.New("invalid_ssh_host_key")
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), nil
}

func sshHostKeyAlgorithms(key ssh.PublicKey) []string {
	formats := []string{key.Type()}
	switch key.Type() {
	case ssh.KeyAlgoRSA:
		formats = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	case ssh.CertAlgoRSAv01:
		formats = []string{ssh.CertAlgoRSASHA512v01, ssh.CertAlgoRSASHA256v01}
	}
	secure := ssh.SupportedAlgorithms().HostKeys
	return slices.DeleteFunc(formats, func(algorithm string) bool { return !slices.Contains(secure, algorithm) })
}
