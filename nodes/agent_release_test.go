package nodes

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReleaseAgentExtractionRejectsPathEscape(t *testing.T) {
	stage := t.TempDir()
	for _, name := range []string{"../outside", "../../manifest.json", "/manifest.json", "agents/../manifest.json"} {
		requireNodeTestSuccess(t, ExtractReleaseAgent(stage, name, strings.NewReader("test-only")))
	}
	entries, err := os.ReadDir(stage)
	requireNodeTestSuccess(t, err)
	if len(entries) != 0 {
		t.Fatal("an unrecognized archive path created files")
	}
	if runtime.GOOS == "windows" {
		return
	}
	outside := t.TempDir()
	requireNodeTestSuccess(t, os.Symlink(outside, filepath.Join(stage, "agents")))
	if err := ExtractReleaseAgent(stage, "manifest.json", strings.NewReader("test-only")); err == nil {
		t.Fatal("agent extraction followed a symlink outside staging")
	}
	if _, err := os.Stat(filepath.Join(outside, "manifest.json")); !os.IsNotExist(err) {
		t.Fatal("agent extraction wrote outside staging")
	}
}
