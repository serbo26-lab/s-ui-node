package service

import "testing"

func TestImportActions(t *testing.T) {
	if _, err := parseImportApps(DefaultImportApps()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		app, pattern string
		valid        bool
	}{
		{"clash", "clashmi://install-config?name=Work&url={encoded}&overwrite=false", true},
		{"clash", "clashmi://install-config?url={encoded}&url=x", false},
		{"clash", "clashmi://install-config?name={encoded}", false},
		{"clash", "clashmi://install-config?url={url}", false},
		{"clash", "clashmi://install-config?url={encoded}#x", false},
		{"clash", "clashmi://other?url={encoded}", false},
		{"happ", "happ://other/{url}", false},
		{"happ", "happ://add/{encoded}", false},
	} {
		if validLaunch(tc.app, tc.pattern) != tc.valid {
			t.Errorf("unexpected launch result for %q", tc.pattern)
		}
	}
	for _, raw := range []string{"https://example.test:0", "https://example.test:99999", "https://example.test/?q=%", "http://example.test"} {
		if validDownload(raw) {
			t.Errorf("accepted %q", raw)
		}
	}
}
