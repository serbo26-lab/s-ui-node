package nodes

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// ExtractReleaseAgent writes only the fixed files shipped in the agent bundle.
func ExtractReleaseAgent(stage, name string, body io.Reader) error {
	var target string
	var mode os.FileMode
	switch name {
	case "s-ui-node-linux-amd64":
		target, mode = "agents/s-ui-node-linux-amd64", 0755
	case "s-ui-node-linux-arm64":
		target, mode = "agents/s-ui-node-linux-arm64", 0755
	case "s-ui-node-host-linux-amd64":
		target, mode = "agents/s-ui-node-host-linux-amd64", 0755
	case "s-ui-node-host-linux-arm64":
		target, mode = "agents/s-ui-node-host-linux-arm64", 0755
	case "s-ui-node-host-linux-amd64.sha256":
		target, mode = "agents/s-ui-node-host-linux-amd64.sha256", 0644
	case "s-ui-node-host-linux-arm64.sha256":
		target, mode = "agents/s-ui-node-host-linux-arm64.sha256", 0644
	case "manifest.json":
		target, mode = "agents/manifest.json", 0644
	case "s-ui-node-linux-amd64.sha256":
		target, mode = "agents/s-ui-node-linux-amd64.sha256", 0644
	case "s-ui-node-linux-arm64.sha256":
		target, mode = "agents/s-ui-node-linux-arm64.sha256", 0644
	default:
		return nil
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir("agents", 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	file, err := root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, body)
	return errors.Join(err, file.Close())
}

// ValidateReleaseAgents checks an optional local release bundle before installation.
func ValidateReleaseAgents(folder string) error {
	if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	bundle, err := loadAgentBundle(folder)
	if err != nil {
		return err
	}
	return validateReleaseFiles(folder, bundle)
}

// ValidatePackagedAgents also requires both host helpers and the panel's
// pinned core. Older agent-only bundles remain readable by the upgrade API.
func ValidatePackagedAgents(folder, core string) error {
	bundle, err := loadAgentBundle(folder)
	if err != nil {
		return err
	}
	if bundle.SingBox != core || len(bundle.Hosts) != 2 || len(bundle.Agents) != 2 {
		return errors.New("agent manifest does not match the panel release")
	}
	return validateReleaseFiles(folder, bundle)
}

func validateReleaseFiles(folder string, bundle agentBundle) error {
	for _, arch := range []string{"amd64", "arm64"} {
		if err := validateReleaseArtifact(folder, "s-ui-node-linux-"+arch, bundle.Agents[arch]); err != nil {
			return err
		}
		if bundle.Hosts != nil {
			if err := validateReleaseArtifact(folder, "s-ui-node-host-linux-"+arch, bundle.Hosts[arch]); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateReleaseArtifact(folder, name, expected string) error {
	digest, err := verifyAgentArtifact(filepath.Join(folder, name))
	if err != nil {
		return err
	}
	if digest != expected {
		return errors.New("agent bundle checksum mismatch")
	}
	return nil
}
