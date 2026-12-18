package cmd

import (
	"bufio"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/service"
)

// The CLI never initialises the logger, so a password check that logged from
// inside the service panicked on a nil logger: `s-ui admin -reset -yes` sets
// "admin", which is weak, and took the process down.
func TestAdminCommandsWithWeakPasswordsDoNotPanic(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	resetAdmin(true)
	if err := updateAdmin("someone", "weak"); err != nil {
		t.Fatal(err)
	}
	user, err := (&service.UserService{}).GetFirstUser()
	if err != nil {
		t.Fatal(err)
	}
	if user.Username != "someone" {
		t.Fatalf("username = %q, want %q", user.Username, "someone")
	}
}

// Without a terminal there is nowhere to read a password without echoing it,
// so the interactive reset must refuse instead of reading a visible line.
func TestReadNewPasswordRefusesWithoutATerminal(t *testing.T) {
	if _, err := readNewPassword(); err == nil {
		t.Fatal("read a password without a terminal")
	}
}

func TestInstallerCommandsReturnUpdateErrors(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	if err := updateAdmin("someone", ""); err == nil {
		t.Fatal("administrator update silently succeeded without a password")
	}
	if err := updateSetting(80000, "", "", "", "", false, 0, ""); err == nil {
		t.Fatal("invalid port silently accepted")
	}
	if err := updateSetting(8080, "", "", "missing.pem", "", false, 0, ""); err == nil {
		t.Fatal("missing certificate silently accepted")
	}
	if err := updateSetting(0, "", "", "cert", "", true, 0, ""); err == nil {
		t.Fatal("conflicting certificate flags silently accepted")
	}
	if err := updateSetting(8443, "/test/", "", "", "", false, 8444, "/sub/"); err != nil {
		t.Fatal(err)
	}
}

func TestInstallerReadsPasswordFromStdin(t *testing.T) {
	for _, value := range []string{"", "\n"} {
		if _, err := readAdminPassword(bufio.NewScanner(strings.NewReader(value))); err == nil {
			t.Fatal("accepted missing password")
		}
	}
	got, err := readAdminPassword(bufio.NewScanner(strings.NewReader(" with spaces \n")))
	if err != nil || got != " with spaces " {
		t.Fatal("password was changed")
	}
}
