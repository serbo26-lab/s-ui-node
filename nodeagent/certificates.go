package nodeagent

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// CertificateStatus describes public certificate material, never a private key,
// provider credentials, raw parser errors or arbitrary filesystem paths.
// Source is storage/config inspection, not an external handshake probe.
type CertificateStatus struct {
	Inbound    string `json:"inbound"`
	Provider   string `json:"provider,omitempty"`
	ServerName string `json:"server_name,omitempty"`
	State      string `json:"state"`
	NotBefore  int64  `json:"not_before,omitempty"`
	NotAfter   int64  `json:"not_after,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
}

// ValidateCertificateReferences also runs on the panel before network I/O.
func ValidateCertificateReferences(config []byte) error {
	var value struct {
		Providers []struct {
			Type    string   `json:"type"`
			Tag     string   `json:"tag"`
			Domains []string `json:"domain"`
		} `json:"certificate_providers"`
		Inbounds []struct {
			Type      string `json:"type"`
			Listen    string `json:"listen"`
			Transport struct {
				Type string `json:"type"`
			} `json:"transport"`
			TLS struct {
				Enabled  bool   `json:"enabled"`
				Provider string `json:"certificate_provider"`
				Reality  struct {
					Enabled bool `json:"enabled"`
				} `json:"reality"`
			} `json:"tls"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(config, &value); err != nil {
		return err
	}
	providers := map[string]bool{}
	for _, p := range value.Providers {
		if strings.TrimSpace(p.Tag) == "" || providers[p.Tag] {
			return errors.New("certificate provider tags must be nonempty and unique")
		}
		if !nodeProviderSupported(p.Type) {
			return errors.New("node certificate provider type is not supported")
		}
		if len(p.Domains) == 0 {
			return errors.New("certificate provider needs at least one domain")
		}
		providers[p.Tag] = true
	}
	for _, i := range value.Inbounds {
		privateBackend := privateWebsiteBackend(i.Listen, i.Type, i.Transport.Type)
		if !privateBackend && missingRequiredTLS(i.Type, i.Transport.Type, i.TLS.Enabled, i.TLS.Reality.Enabled) {
			return errors.New("this node inbound needs regular TLS")
		}
		if i.TLS.Enabled && i.TLS.Provider != "" && !providers[i.TLS.Provider] {
			return errors.New("TLS references an unknown node certificate provider")
		}
	}
	return nil
}

func nodeProviderSupported(kind string) bool {
	return kind == "acme" || kind == "cloudflare-origin-ca"
}

func privateWebsiteBackend(listen, kind, transport string) bool {
	return net.ParseIP(listen).IsLoopback() && kind == "trojan" &&
		(transport == "ws" || transport == "httpupgrade" || transport == "http" || transport == "grpc")
}

func (r *CoreRuntime) prepareCertificates(config []byte, create bool) ([]byte, error) {
	return r.prepareRuntimeCertificates(config, create, nil)
}

func (r *CoreRuntime) prepareRuntimeCertificates(config []byte, create bool, bundle managedTLSBundle) ([]byte, error) {
	if err := ValidateCertificateReferences(config); err != nil {
		return nil, err
	}
	var value map[string]interface{}
	if err := json.Unmarshal(config, &value); err != nil {
		return nil, err
	}
	providers, _ := value["certificate_providers"].([]interface{})
	used := map[string]bool{}
	providerTags := map[string]bool{}
	for _, item := range providers {
		provider := item.(map[string]interface{})
		providerTags[provider["tag"].(string)] = true
		if err := r.prepareProvider(provider, used, create); err != nil {
			return nil, err
		}
	}
	inbounds, _ := value["inbounds"].([]interface{})
	providers, added, err := r.managedTLSProviders(inbounds, providers, providerTags, bundle)
	if err != nil {
		return nil, err
	}
	if added {
		value["certificate_providers"] = providers
	}
	if r.stateDirectory != "" {
		resolveCertificatePaths(value["inbounds"], r.stateDirectory)
	}
	return json.Marshal(value)
}

func (r *CoreRuntime) managedTLSProviders(inbounds, providers []interface{}, providerTags map[string]bool, bundle managedTLSBundle) ([]interface{}, bool, error) {
	managedTags := map[string]bool{}
	for _, item := range inbounds {
		inbound, _ := item.(map[string]interface{})
		tag, err := r.managedCertificateTag(inbound, bundle)
		if err != nil {
			return nil, false, err
		}
		if tag == "" || managedTags[tag] {
			continue
		}
		if providerTags[tag] {
			return nil, false, errors.New("managed_certificate_provider_conflict")
		}
		managedTags[tag] = true
		providers = append(providers, map[string]interface{}{"type": managedTLSProvider, "tag": tag})
	}
	return providers, len(managedTags) > 0, nil
}

func privateDirectory(root, relative string) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	current := root
	for _, part := range strings.Split(relative, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		if err := os.Mkdir(current, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := os.Lstat(current)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("certificate storage must not contain symlinks")
		}
		if err := os.Chmod(current, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func certificateFromPEM(body []byte) *x509.Certificate {
	block, _ := pem.Decode(body)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil
	}
	cert, _ := x509.ParseCertificate(block.Bytes)
	return cert
}

func missingRequiredTLS(kind, transport string, enabled, reality bool) bool {
	return RequiresRegularTLS(kind, transport) && (!enabled || reality)
}
