package nodehost

import (
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"time"
)

//go:embed certificate.py
var CertificatePython string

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
