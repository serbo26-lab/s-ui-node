package nodewebsite

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"
)

func websiteTransport(settings Settings) (*http.Transport, error) {
	certificate, err := os.ReadFile(settings.CertificatePath)
	if err != nil {
		return nil, errors.New("node_website_certificate_unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) {
		return nil, errors.New("node_website_certificate_invalid")
	}
	block, _ := pem.Decode(certificate)
	if block == nil {
		return nil, errors.New("node_website_certificate_invalid")
	}
	expected := sha256.Sum256(block.Bytes)
	return &http.Transport{Proxy: nil, DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: settings.Domain,
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.PeerCertificates) == 0 || sha256.Sum256(state.PeerCertificates[0].Raw) != expected {
					return errors.New("node_website_certificate_not_applied")
				}
				return nil
			}}}, nil
}

func confirmWebsite(ctx context.Context, plan Plan) error {
	transport, err := websiteTransport(plan.Settings)
	if err != nil {
		return err
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: time.Second}
	addresses := websiteProbeAddresses(plan)
	for {
		complete := true
		for _, address := range addresses {
			if !websiteResponse(client, address) {
				complete = false
				break
			}
		}
		if complete {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("node_website_nginx_not_ready")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func websiteProbeAddresses(plan Plan) []string {
	addresses := []string{"http://127.0.0.1:" + strconv.Itoa(int(plan.HTTP)), "https://127.0.0.1:" + strconv.Itoa(int(plan.HTTPS))}
	for _, site := range plan.Sites {
		if site.Shared {
			continue
		}
		bind := site.Listen
		if bind == "::" || bind == "0.0.0.0" {
			bind = "127.0.0.1"
		}
		addresses = append(addresses, "https://"+net.JoinHostPort(bind, strconv.Itoa(int(site.Port))))
	}
	for _, listener := range plan.Public {
		if listener.Network == "tcp" {
			addresses = append(addresses, "https://127.0.0.1:"+strconv.Itoa(int(listener.Port)))
		}
	}
	return addresses
}

func websiteResponse(client *http.Client, address string) bool {
	response, err := client.Get(address)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, int64(len(ComingSoon)+1)))
	return err == nil && response.StatusCode == http.StatusOK && string(body) == ComingSoon
}
