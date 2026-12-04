package nodeagent

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/alireza0/s-ui/nodewebsite"
)

func (r *CoreRuntime) prepareWebsite(config []byte) ([]byte, *nodewebsite.Plan, error) {
	settings, err := nodewebsite.SettingsFromConfig(config)
	if err != nil || settings == nil {
		return config, nil, err
	}
	if r.stateDirectory == "" {
		return nil, nil, errors.New("node_website_state_required")
	}
	prepared, plan, err := r.website.Prepare(config)
	if err != nil {
		return nil, nil, err
	}
	if settings.CertificatePath == "managed:primary" && settings.KeyPath == "managed:primary" {
		if r.certificateResolver == nil {
			return nil, nil, errors.New("node_website_certificate_unavailable")
		}
		meta, err := r.certificateResolver(settings.Domain)
		if err != nil {
			return nil, nil, err
		}
		plan.Settings.CertificatePath, plan.Settings.KeyPath = meta.CertificatePath, meta.KeyPath
	}
	for _, path := range []*string{&plan.Settings.CertificatePath, &plan.Settings.KeyPath} {
		if !filepath.IsAbs(*path) {
			*path = filepath.Join(r.stateDirectory, *path)
		}
	}
	return prepared, plan, nil
}

func (r *CoreRuntime) applyWebsite(plan *nodewebsite.Plan) error {
	if r.website == nil {
		return nil
	}
	if err := r.website.Apply(plan); err != nil {
		return err
	}
	r.websitePlan = plan
	return nil
}

func (r *CoreRuntime) closeWebsite() error {
	r.websitePlan = nil
	if r.website == nil {
		return nil
	}
	return r.website.Close()
}

func (r *CoreRuntime) websiteCertificateStatuses() []CertificateStatus {
	if r.websitePlan == nil || r.website == nil || !r.website.Ready() {
		return nil
	}
	plan := r.websitePlan
	certificate, err := os.ReadFile(plan.Settings.CertificatePath)
	if err != nil {
		return nil
	}
	leaf := certificateFromPEM(certificate)
	result := make([]CertificateStatus, 0, len(plan.Sites))
	for _, site := range plan.Sites {
		status := CertificateStatus{Inbound: site.Tag, ServerName: plan.Settings.Domain, State: "missing"}
		fillCertificateStatus(&status, leaf)
		result = append(result, status)
	}
	return result
}
