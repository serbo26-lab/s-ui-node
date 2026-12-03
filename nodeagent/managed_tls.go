package nodeagent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"path/filepath"

	"github.com/alireza0/s-ui/core"
	"github.com/sagernet/sing-box/adapter"
	sbCertificate "github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

const managedTLSProvider = "sui-node-managed"

type managedTLSBundle map[string]*tls.Certificate

type managedTLSService struct {
	tag     string
	runtime *CoreRuntime
}

func (s *managedTLSService) Type() string                   { return managedTLSProvider }
func (s *managedTLSService) Tag() string                    { return s.tag }
func (s *managedTLSService) Start(adapter.StartStage) error { return nil }
func (s *managedTLSService) Close() error                   { return nil }

func (s *managedTLSService) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if cert := s.runtime.managedTLSCertificate(s.tag); cert != nil {
		return cert, nil
	}
	return nil, errors.New("managed_certificate_unavailable")
}

func (r *CoreRuntime) managedTLSCertificate(tag string) *tls.Certificate {
	if bundle := r.managedTLS.Load(); bundle != nil {
		return (*bundle)[tag]
	}
	return nil
}

func (r *CoreRuntime) managedTLSContext(ctx context.Context) context.Context {
	registry := core.CertificateProviderRegistry()
	sbCertificate.Register(registry, managedTLSProvider, func(_ context.Context, _ log.ContextLogger, tag string, _ struct{}) (adapter.CertificateProviderService, error) {
		return &managedTLSService{tag: tag, runtime: r}, nil
	})
	ctx = service.ContextWith[option.CertificateProviderOptionsRegistry](ctx, registry)
	return service.ContextWith[adapter.CertificateProviderRegistry](ctx, registry)
}

func (r *CoreRuntime) loadManagedTLS(name string, bundle managedTLSBundle, tag string) error {
	if bundle[tag] != nil {
		return nil
	}
	meta, err := r.certificateResolver(name)
	if err != nil || bundle == nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(r.stateDirectory, filepath.FromSlash(meta.CertificatePath)),
		filepath.Join(r.stateDirectory, filepath.FromSlash(meta.KeyPath)))
	if err != nil {
		return errors.New("managed_certificate_keypair_invalid")
	}
	if cert.Leaf == nil {
		cert.Leaf, err = x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return errors.New("managed_certificate_keypair_invalid")
		}
	}
	bundle[tag] = &cert
	return nil
}
