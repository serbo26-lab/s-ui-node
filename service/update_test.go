package service

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/nodes"
)

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"1.6.7", "1.6.6", true},
		{"v1.7.0", "1.6.6", true},
		{"1.10.0", "1.9.9", true},
		{"1.6.6", "1.6.6", false},
		{"1.6.5", "1.6.6", false},
		{"1.6.6.1", "1.6.6", true},
		{"1.6", "1.6.0", false},
		{"1.7.0-beta", "1.6.6", false},
		{"", "1.6.6", false},
		{"1.6.7", "dev", false},
	}
	for _, tc := range cases {
		if got := isNewerVersion(tc.latest, tc.current); got != tc.want {
			t.Errorf("isNewerVersion(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestChecksumFor(t *testing.T) {
	sums := "aaa  s-ui-linux-amd64.tar.gz\nBBB *s-ui-linux-arm64.tar.gz\nccc  s-ui-windows-amd64.zip\n"
	if got := checksumFor(sums, "s-ui-linux-amd64.tar.gz"); got != "aaa" {
		t.Errorf("plain entry = %q", got)
	}
	if got := checksumFor(sums, "s-ui-linux-arm64.tar.gz"); got != "bbb" {
		t.Errorf("binary entry = %q", got)
	}
	if got := checksumFor(sums, "s-ui-linux-386.tar.gz"); got != "" {
		t.Errorf("missing entry = %q", got)
	}
}

func TestPanelVersionWithCoreVersionOutput(t *testing.T) {
	for output, expected := range map[string]string{
		"S-UI Panel\t 1.6.10\nSing-Box\t v1.14.7\n": "1.6.10",
		"S-UI Panel 1.6.1\r\nSing-Box v1.6.10\r\n":  "1.6.1",
		"Sing-Box v1.6.10\n":                        "",
		"S-UI Panel\n":                              "",
		"S-UI Panel 1.6.10 unexpected\n":            "",
	} {
		if got := parsePanelVersion(output); got != expected {
			t.Errorf("parsePanelVersion(%q) = %q, want %q", output, got, expected)
		}
	}
}

func TestExtractReleaseIgnoresOtherPaths(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "r.tar.gz")
	writeTestRelease(t, archive, map[string]string{
		"s-ui/sui":                    "bin",
		"s-ui/SOURCE.txt":             "build",
		"s-ui/SHA256SUMS":             "sums",
		"s-ui/s-ui.sh":                "sh",
		"../sui":                      "evil",
		"s-ui/../../x":                "evil",
		"other/s-ui.sh":               "evil",
		"s-ui/s-ui.service":           "unit",
		"s-ui/install-transaction.sh": "transaction",
	})

	out := filepath.Join(dir, "out")
	os.Mkdir(out, 0700)
	if err := extractRelease(archive, out); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(out)
	if len(entries) != 6 {
		t.Fatalf("extracted %d files, want 6", len(entries))
	}
	for name, want := range map[string]string{"SOURCE.txt": "build", "SHA256SUMS": "sums"} {
		if b, err := os.ReadFile(filepath.Join(out, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q, err=%v", name, b, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(out, "sui")); string(b) != "bin" {
		t.Errorf("sui = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "s-ui.sh")); string(b) != "sh" {
		t.Errorf("s-ui.sh = %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
		t.Error("an entry escaped the destination")
	}
}

func TestReleaseAgentsExtractAndValidate(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "release.tar.gz")
	amd64, arm64 := "amd64 test agent", "arm64 test agent"
	amd64Sum, arm64Sum := sha256.Sum256([]byte(amd64)), sha256.Sum256([]byte(arm64))
	writeTestRelease(t, archive, map[string]string{
		"s-ui/sui":                                 "panel",
		"s-ui/agents/s-ui-node-linux-amd64":        amd64,
		"s-ui/agents/s-ui-node-linux-arm64":        arm64,
		"s-ui/agents/s-ui-node-linux-amd64.sha256": fmt.Sprintf("%x  s-ui-node-linux-amd64\n", amd64Sum),
		"s-ui/agents/s-ui-node-linux-arm64.sha256": fmt.Sprintf("%x  s-ui-node-linux-arm64\n", arm64Sum),
		"s-ui/agents/manifest.json":                fmt.Sprintf(`{"sing_box_version":"v9.9.9","agents":{"amd64":"%x","arm64":"%x"}}`, amd64Sum, arm64Sum),
		"s-ui/agents/unexpected":                   "ignored",
	})
	stage := filepath.Join(dir, "stage")
	requireNodeTestSuccess(t, os.Mkdir(stage, 0700))
	requireNodeTestSuccess(t, extractRelease(archive, stage))
	requireNodeTestSuccess(t, nodes.ValidateReleaseAgents(filepath.Join(stage, "agents")))
	if _, err := os.Stat(filepath.Join(stage, "agents", "unexpected")); !os.IsNotExist(err) {
		t.Fatal("unexpected archive member was extracted")
	}
	requireNodeTestSuccess(t, os.WriteFile(filepath.Join(stage, "agents", "s-ui-node-linux-amd64"), []byte("corrupt"), 0755))
	if err := nodes.ValidateReleaseAgents(filepath.Join(stage, "agents")); err == nil {
		t.Fatal("corrupt bundle was accepted")
	}
}

func writeTestRelease(t *testing.T, archive string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(archive)
	requireNodeTestSuccess(t, err)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		requireNodeTestSuccess(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(body)), Typeflag: tar.TypeReg}))
		_, err := tw.Write([]byte(body))
		requireNodeTestSuccess(t, err)
	}
	requireNodeTestSuccess(t, tw.Close())
	requireNodeTestSuccess(t, gz.Close())
	requireNodeTestSuccess(t, f.Close())
}

func TestReleaseTagPattern(t *testing.T) {
	for tag, want := range map[string]bool{"v1.6.7": true, "1.7.0": true, "v1.7.0-beta": false, "v1;rm": false, "": false} {
		if got := releaseTagPattern.MatchString(tag); got != want {
			t.Errorf("tag %q: got %v, want %v", tag, got, want)
		}
	}
}

func TestOptionalAgentExtractionKeepsPanelUpdateAvailable(t *testing.T) {
	stage := t.TempDir()
	// A non-directory agent target forces extraction failure without touching it.
	requireNodeTestSuccess(t, os.WriteFile(filepath.Join(stage, "agents"), []byte("foreign"), 0600))
	archive := filepath.Join(t.TempDir(), "release.tar.gz")
	writeTestRelease(t, archive, map[string]string{"s-ui/sui": "panel", "s-ui/agents/manifest.json": "invalid"})
	requireNodeTestSuccess(t, extractRelease(archive, stage))
	body, err := os.ReadFile(filepath.Join(stage, "sui"))
	requireNodeTestSuccess(t, err)
	if string(body) != "panel" {
		t.Fatal("optional bundle failure prevented panel extraction")
	}
}

func TestRestartCommandIgnoresWritablePATH(t *testing.T) {
	if _, err := systemExecutable("systemd-run"); err != nil {
		t.Skip("systemd is not installed")
	}
	directory := t.TempDir()
	for _, name := range []string{"systemd-run", "systemctl", "sleep"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte("#!/bin/sh\nexit 99\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", directory)
	t.Setenv("SUI_DB_FOLDER", "/var/lib/example-panel")
	command, err := restartCommand("/usr/local/.s-ui-update-fixture")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(command.Path) || strings.HasPrefix(command.Path, directory) {
		t.Fatal("restart resolved a tool from the writable PATH")
	}
	args := strings.Join(command.Args, " ")
	if !strings.Contains(args, "SUI_DB_FOLDER=/var/lib/example-panel") || !strings.Contains(args, "/usr/local/.s-ui-update-fixture/install-transaction.sh") {
		t.Fatal("restart lost the database environment or migration")
	}
	if strings.Contains(args, " -c ") || !strings.Contains(args, "--wait") {
		t.Fatal("update must execute the shared transaction directly")
	}
}

func TestRestartCommandRejectsUnsafeInstallPaths(t *testing.T) {
	for _, filename := range []string{"relative/stage", "/usr/local/.s-ui-update-;false", "/usr/local/.s-ui-update-\nstage", "/opt/stage"} {
		if _, err := restartCommand(filename); err == nil {
			t.Fatal("unsafe install path was accepted")
		}
	}
}

func TestExtractReleaseSkipsArchiveLinks(t *testing.T) {
	directory := t.TempDir()
	archive := filepath.Join(directory, "release.tar.gz")
	file, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	for _, header := range []*tar.Header{
		{Name: "s-ui/s-ui.sh", Typeflag: tar.TypeSymlink, Linkname: "../../outside", Mode: 0755},
		{Name: "s-ui/s-ui.service", Typeflag: tar.TypeLink, Linkname: "../../outside", Mode: 0644},
		{Name: "s-ui/sui", Typeflag: tar.TypeReg, Mode: 0755, Size: 5},
	} {
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte("panel")); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, finish := range []func() error{tw.Close, gz.Close, file.Close} {
		if err := finish(); err != nil {
			t.Fatal(err)
		}
	}
	output := filepath.Join(directory, "output")
	if err := os.Mkdir(output, 0700); err != nil {
		t.Fatal(err)
	}
	if err := extractRelease(archive, output); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(output)
	if err != nil || len(entries) != 1 || entries[0].Name() != "sui" {
		t.Fatal("archive links were extracted", err)
	}
}
