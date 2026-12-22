package service

import (
	"testing"
)

func TestPasswordStrengthWarning(t *testing.T) {
	for _, tc := range []struct {
		password string
		weak     bool
	}{
		{"admin", true},
		{"short1A", true},
		{"alllowercase1", true},
		{"ALLUPPERCASE1", true},
		{"NoDigitsHere", true},
		{"Strong1Password", false},
		{" Spaced 1Pass ", false},
	} {
		if got := PasswordStrengthWarning(tc.password) != ""; got != tc.weak {
			t.Errorf("%q: weak=%v, want %v", tc.password, got, tc.weak)
		}
	}
}

// Once a password change has been answered, a changePass that passed its own
// check earlier must not be stored on top of it: requests that "changed" the
// old password to itself kept it alive and reverted the confirmed change.
func TestChangePassIsNotUndoneByOneInFlight(t *testing.T) {
	settingTestDB(t)
	s := &UserService{}
	const stolen, replaced = "Stolen1Password", "Replaced1Password"
	if err := s.UpdateFirstUser("admin", stolen); err != nil {
		t.Fatal(err)
	}

	// Hold the exact account snapshot used by an in-flight request. It is
	// deterministic which compare-and-swap wins and which one must fail.
	before, err := s.GetFirstUser()
	if err != nil {
		t.Fatal(err)
	}
	stale := *before
	if _, err := s.ChangePass(before, stolen, "admin", replaced); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangePass(&stale, stolen, "admin", stolen); err == nil {
		t.Fatal("stale credential update was accepted")
	}
	if s.CheckUser("admin", replaced, "127.0.0.1") == nil {
		t.Error("the password the change stored is not accepted")
	}
	if s.CheckUser("admin", stolen, "127.0.0.1") != nil {
		t.Error("the replaced password is still accepted")
	}
}
