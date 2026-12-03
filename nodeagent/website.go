package nodeagent

import (
	"errors"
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
	return r.website.Apply(plan)
}

func (r *CoreRuntime) closeWebsite() error {
	if r.website == nil {
		return nil
	}
	return r.website.Close()
}
