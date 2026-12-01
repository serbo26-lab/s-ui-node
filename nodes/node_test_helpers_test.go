package nodes

import (
	"strings"
	"testing"
)

func requireNodeTestSuccess(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixtureSSHHostKey(t *testing.T) string {
	t.Helper()
	_, public, err := newSSHKey()
	requireNodeTestSuccess(t, err)
	return strings.TrimSpace(public)
}
