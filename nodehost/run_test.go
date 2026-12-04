package nodehost

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func fixtureConfig() Config {
	return Config{NodeID: 7, Owner: strings.Repeat("a", 32), ControlPort: 16501, SSHUID: 0, AuthorizedKey: "ssh-ed25519 Zml4dHVyZQ==", BootstrapID: "fixture-bootstrap-0001"}
}

func TestSelectorsRejectShellAndArgumentInjection(t *testing.T) {
	for _, s := range []string{"", "sh", "bash -c id", "sftp", "scp -t /etc", Prefix + "info;id", Prefix + "control /etc", Prefix + "info\n"} {
		if validOperation(s) {
			t.Fatalf("accepted selector %q", s)
		}
	}
	for _, args := range [][]string{{Prefix + "info", "--config=/tmp/host.json"}, {"--config", Prefix + "control"}, nil} {
		if Run(t.Context(), args, strings.NewReader("{}"), &bytes.Buffer{}) == nil {
			t.Fatal("accepted argument override")
		}
	}
}

func TestOperationsRejectPrivilegeAndScopeOverrides(t *testing.T) {
	for op, body := range map[string]string{
		"info":      `{"id":9}`,
		"website":   `{"command":"id","path":"/etc/nginx"}`,
		"listeners": `{"probes":[],"control_port":22}`,
		"firewall":  `{"listeners":[],"name":"foreign"}`,
		"upgrade":   `{"action":"activate","sha256":"aaa","path":"/etc/passwd"}`,
		"retire":    `{"unit":"foreign.service"}`,
		"reboot":    `{"request_key":"fixture-reboot-0001","requested_at":123,"command":"id"}`,
		"uninstall": `{"owner":"foreign"}`,
		"upload":    `{"sha256":"` + strings.Repeat("a", 64) + `","size":3,"target":"host"}` + "\n",
	} {
		t.Run(op, func(t *testing.T) {
			if operation(t.Context(), fixtureConfig(), Prefix+op, strings.NewReader(body), &bytes.Buffer{}) == nil {
				t.Fatal("accepted scope override")
			}
		})
	}
}

func TestFirewallAndUpgradeRejectInvalidParameters(t *testing.T) {
	for _, body := range []string{`{"listeners":[{"network":"tcp","port":0}]}`, `{"listeners":[{"network":"shell","port":443}]}`, `{"certificate":true,"listeners":[{"network":"tcp","port":22}]}`} {
		if operation(context.Background(), fixtureConfig(), Prefix+"firewall", strings.NewReader(body), &bytes.Buffer{}) == nil {
			t.Fatal("accepted invalid firewall rule")
		}
	}
	for _, body := range []string{`{"action":"exec","sha256":""}`, `{"action":"activate","sha256":"../../host"}`} {
		if operation(t.Context(), fixtureConfig(), Prefix+"upgrade", strings.NewReader(body), &bytes.Buffer{}) == nil {
			t.Fatal("accepted invalid upgrade")
		}
	}
}

func TestConfigRejectsInvalidOwnerAndIdentity(t *testing.T) {
	c := fixtureConfig()
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*Config){func(c *Config) { c.Owner = "../../etc" }, func(c *Config) { c.NodeID = 0 }, func(c *Config) { c.ControlPort = 22 }, func(c *Config) { c.AuthorizedKey += "\ncommand=sh" }} {
		bad := c
		edit(&bad)
		if bad.validate() == nil {
			t.Fatal("accepted invalid configuration")
		}
	}
	var output bytes.Buffer
	if err := operation(t.Context(), c, Prefix+"info", strings.NewReader("{}"), &output); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if json.Unmarshal(output.Bytes(), &got) != nil || got["owner"] != c.Owner {
		t.Fatal("wrong host identity")
	}
}
