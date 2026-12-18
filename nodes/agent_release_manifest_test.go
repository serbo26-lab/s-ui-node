package nodes

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPackagedAgentBundleMustMatchPanel(t *testing.T) {
	dir := t.TempDir()
	const core = "v1.14.9"
	bundle := agentBundle{SingBox: core, Agents: map[string]string{}, Hosts: map[string]string{}}
	for role, digests := range map[string]map[string]string{"node": bundle.Agents, "node-host": bundle.Hosts} {
		for _, arch := range []string{"amd64", "arm64"} {
			file := "s-ui-" + role + "-linux-" + arch
			content := []byte("fixture " + file)
			digests[arch] = fmt.Sprintf("%x", sha256.Sum256(content))
			requireNodeTestSuccess(t, os.WriteFile(filepath.Join(dir, file), content, 0700))
			requireNodeTestSuccess(t, os.WriteFile(filepath.Join(dir, file+".sha256"), []byte(digests[arch]+"  "+file+"\n"), 0600))
		}
	}
	save := func() {
		body, err := json.Marshal(bundle)
		requireNodeTestSuccess(t, err)
		requireNodeTestSuccess(t, os.WriteFile(filepath.Join(dir, "manifest.json"), body, 0600))
	}
	save()
	requireNodeTestSuccess(t, ValidatePackagedAgents(dir, core))
	if ValidatePackagedAgents(dir, "v1.14.8") == nil {
		t.Error("accepted a different core")
	}
	bundle.Hosts["arm64"] = bundle.Hosts["amd64"]
	save()
	if ValidatePackagedAgents(dir, core) == nil {
		t.Error("accepted the wrong host artifact")
	}
	bundle.Hosts = nil
	save()
	if ValidatePackagedAgents(dir, core) == nil {
		t.Error("accepted an incomplete release")
	}
	requireNodeTestSuccess(t, ValidateReleaseAgents(dir))
}
