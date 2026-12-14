package cmd

import (
	"strings"
	"testing"
)

func TestBotCommandGrantRequiresAnExplicitCredentialCommandAndAction(t *testing.T) {
	valid := []string{"--integration", "integration-example", "--credential-id", strings.Repeat("a", 64), "--command", "renew", "--action", "allow"}
	value, err := parseCommandGrant(valid)
	if err != nil || !value.allowed || value.command != "renew" {
		t.Fatal("explicit command permission was not parsed")
	}
	for _, args := range [][]string{nil, valid[:6], append(append([]string{}, valid...), "extra"),
		{"--integration", "integration-example", "--credential-id", "bti_synthetic-raw-token", "--command", "renew", "--action", "allow"},
		{"--integration", "integration-example", "--credential-id", strings.Repeat("a", 64), "--command", "provision", "--action", "allow"},
	} {
		if _, err := parseCommandGrant(args); err == nil {
			t.Fatal("implicit, unsupported or token-valued grant was accepted")
		}
	}
}
