package botintegration

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestCursorIsSignedBoundToIntegrationAndCredentialAndExpires(t *testing.T) {
	key := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	position := cursorPosition{ID: "profile-one", Name: " Exact Group ", Integration: "integration-one", Credential: "digest-one", Until: 1900}
	value, err := encodeCursor(position, key)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeCursor(value, key, position.Integration, position.Credential, 100)
	if err != nil || decoded != position {
		t.Fatalf("cursor did not round-trip: %v", err)
	}
	for _, candidate := range []struct {
		value, integration, credential string
		now                            int64
	}{
		{value + "x", position.Integration, position.Credential, 100},
		{value, "another-integration", position.Credential, 100},
		{value, position.Integration, "rotated-credential", 100},
		{value, position.Integration, position.Credential, 1900},
		{value, position.Integration, position.Credential, 1},
		{strings.Repeat("x", 2049), position.Integration, position.Credential, 100},
		{"invalid", position.Integration, position.Credential, 100},
	} {
		if _, err := decodeCursor(candidate.value, key, candidate.integration, candidate.credential, candidate.now); !errors.Is(err, ErrInput) {
			t.Fatalf("invalid cursor accepted: %v", err)
		}
	}
	if _, err := encodeCursor(position, "not-a-key"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("invalid persistent signing key accepted")
	}
}

func TestRandomReferencesAndCredentialDigestDoNotContainRawToken(t *testing.T) {
	first, err := randomReference("bg_")
	if err != nil {
		t.Fatal(err)
	}
	second, err := randomReference("bg_")
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) != 35 || !strings.HasPrefix(first, "bg_") {
		t.Fatal("references are not independent")
	}
	if digest("synthetic-token") == "synthetic-token" || len(digest("synthetic-token")) != 64 {
		t.Fatal("credential digest has wrong representation")
	}
}
