package nodehost

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

//go:embed uninstall.py
var UninstallPython string

func validCertificate(r CertificateRequest) error {
	if len(r.CA)+len(r.Certificate)+len(r.Key) > 128<<10 {
		return errScope
	}
	pair, err := tls.X509KeyPair([]byte(r.Certificate), []byte(r.Key))
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(r.CA)) {
		return errScope
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: time.Now(), DNSName: "localhost", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	return err
}

func installCertificate(ctx context.Context, c Config, r CertificateRequest, output io.Writer) error {
	root, err := os.OpenRoot("/etc/s-ui-nodes/" + c.Slot())
	if err != nil {
		return err
	}
	defer root.Close()
	files := map[string][]byte{"ca.pem": []byte(r.CA), "cert.pem": []byte(r.Certificate), "key.pem": []byte(r.Key)}
	previous := make(map[string][]byte, len(files))
	for name := range files {
		body, err := readCredential(root, name)
		if err != nil {
			return err
		}
		previous[name] = body
	}

	if err = replaceCredentials(root, files); err == nil {
		err = restartService(ctx, c)
	}
	if err != nil {
		restoreErr := replaceCredentials(root, previous)
		rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 70*time.Second)
		defer cancel()
		return errors.Join(err, restoreErr, restartService(rollback, c))
	}
	return json.NewEncoder(output).Encode(map[string]bool{"renewed": true})
}

func replaceCredentials(root *os.Root, files map[string][]byte) error {
	for _, name := range []string{"ca.pem", "cert.pem", "key.pem"} {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return err
		}
		temporary := ".credential-" + hex.EncodeToString(nonce[:])
		file, err := root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, writeErr := file.Write(files[name])
		syncErr := file.Sync()
		closeErr := file.Close()
		if err = errors.Join(writeErr, syncErr, closeErr); err == nil {
			err = root.Rename(temporary, name)
		}
		if err != nil {
			_ = root.Remove(temporary)
			return err
		}
	}
	return nil
}

func restartService(ctx context.Context, c Config) error {
	ctx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	service := "s-ui-node-" + c.Slot() + ".service"
	for _, args := range [][]string{{"restart", service}, {"is-active", "--quiet", service}} {
		cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", args...)
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8"}
		cmd.WaitDelay = 5 * time.Second
		if err := cmd.Run(); err != nil {
			return errors.New("control certificate restart failed")
		}
	}
	return nil
}

func readCredential(root *os.Root, name string) ([]byte, error) {
	metadata, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !metadata.Mode().IsRegular() || !rootOwned(metadata) || metadata.Mode().Perm()&0077 != 0 {
		return nil, errScope
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	body, readErr := io.ReadAll(io.LimitReader(file, (128<<10)+1))
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		return nil, errors.Join(readErr, closeErr)
	}
	if len(body) > 128<<10 {
		return nil, errScope
	}
	return body, nil
}
