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

func TestShadowrocketCatalogValidation(t *testing.T) {
	apps, err := parseImportApps(DefaultImportApps())
	if err != nil || len(apps) != 3 || apps[ShadowrocketApp].Launch != "shadowrocket://add/{url}" {
		t.Fatal("missing default quick import")
	}
	for _, pattern := range []string{ShadowrocketJune, "shadowrocket://add/{url}"} {
		if !validLaunch(ShadowrocketApp, pattern) || validLaunch("clash", pattern) || validLaunch("happ", pattern) {
			t.Fatal("mixed app actions")
		}
	}
	for _, pattern := range []string{"", "javascript:void(0)", "https://downloads.invalid/{url}", "happ://add/{url}", "shadowrocket://config/add/{url}", "shadowrocket://add/sub://{base64}#{remarks}", ShadowrocketJune + "&url={url}"} {
		if validLaunch(ShadowrocketApp, pattern) {
			t.Error("accepted a non-catalog action")
		}
	}
	for _, raw := range []string{`https://store.invalid/{url}`, `https://store.invalid/?q={remarks}`, `https://store.invalid/<tag>`, `https://store.invalid/"`, `https://name@store.invalid/`, `https://store.invalid/\bad`} {
		if validDownload(raw) {
			t.Error("accepted a dynamic or malformed download")
		}
	}
}

func TestImportCatalogRejectsInvalidThirdEntry(t *testing.T) {
	for _, entry := range []string{`null`, `{}`, `{"disabled":true,"launch":"javascript:void(0)"}`, `{"launch":"shadowrocket://add/{url}","us":"http://store.invalid"}`, `{"launch":"shadowrocket://add/{url}","disabled":"false"}`} {
		raw := `{"clash":{"launch":"clashmi://install-config?url={encoded}"},"happ":{"launch":"happ://add/{url}"},"shadowrocket":` + entry + "}"
		if _, err := parseImportApps(raw); err == nil {
			t.Errorf("accepted invalid Shadowrocket record")
		}
	}
}
