package sub

import (
	"gopkg.in/yaml.v3"
	"testing"
)

func TestClashConstructorInvalidTemplate(t *testing.T) {
	outbounds := []map[string]interface{}{}
	for _, input := range []string{"[", "[]", "null", "  ", "mode: rule\nmode: direct"} {
		if _, err := convertToClashMeta(&outbounds, input, ClashGenerationOptions{}); err == nil {
			t.Errorf("invalid template accepted: %q", input)
		}
	}
}

func TestClashConstructorPreservesTemplate(t *testing.T) {
	outbounds := []map[string]interface{}{}
	input := "mode: rule\nrules: ['MATCH,DIRECT']\ncustom-key: {enabled: true}\n"
	output, err := convertToClashMeta(&outbounds, input, ClashGenerationOptions{NoDefaultGroups: true})
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]interface{}
	if err := yaml.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["mode"] != "rule" || parsed["custom-key"] == nil {
		t.Fatalf("valid configuration was lost: %s", output)
	}
}

func TestClashConstructorDraftFlags(t *testing.T) {
	outbounds := []map[string]interface{}{{"type": "vless", "tag": "Fixture UDP", "server": "192.0.2.2", "server_port": 443, "uuid": "00000000-0000-4000-8000-000000000001"}}
	input := "proxy-groups:\n  - name: Choice\n    type: select\n    proxies: [all]\nrules: ['MATCH,Choice']\n"
	output, err := convertToClashMeta(&outbounds, input, ClashGenerationOptions{NoDefaultGroups: true, SupportAll: true, DefaultUDP: true})
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Proxies []map[string]interface{} `yaml:"proxies"`
		Groups  []struct {
			Name    string
			Proxies []string
		} `yaml:"proxy-groups"`
	}
	if err := yaml.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Proxies) != 1 || parsed.Proxies[0]["name"] != "Fixture UDP" || parsed.Proxies[0]["udp"] != true {
		t.Fatalf("unexpected proxies: %s", output)
	}
	if len(parsed.Groups) != 1 || parsed.Groups[0].Name != "Choice" || len(parsed.Groups[0].Proxies) != 1 || parsed.Groups[0].Proxies[0] != "Fixture UDP" {
		t.Fatalf("unexpected groups: %s", output)
	}
}
