package service

import (
	"strings"
	"testing"
)

func TestForkUpdateSource(t *testing.T) {
	if latestReleaseURL != "https://api.github.com/repos/serbo26-lab/s-ui-node/releases/latest" {
		t.Fatal("release discovery must use the fork")
	}
	if releaseDownloadURL != "https://github.com/serbo26-lab/s-ui-node/releases/download/" {
		t.Fatal("release archives must use the same fork")
	}
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"fork", `{"tag_name":"v1.7.0","html_url":"https://github.com/serbo26-lab/s-ui-node/releases/tag/v1.7.0"}`, true},
		{"upstream", `{"tag_name":"v1.7.0","html_url":"https://github.com/alireza0/s-ui/releases/tag/v1.7.0"}`, false},
		{"other fork", `{"tag_name":"v1.7.0","html_url":"https://github.com/example/panel/releases/tag/v1.7.0"}`, false},
		{"unsafe scheme", `{"tag_name":"v1.7.0","html_url":"javascript:alert(1)"}`, false},
		{"missing tag", `{"html_url":"https://github.com/serbo26-lab/s-ui-node/releases/tag/v1.7.0"}`, false},
		{"invalid response", `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tag, url, err := decodeLatestRelease(strings.NewReader(tc.body))
			if tc.valid {
				if err != nil || tag != "v1.7.0" || url != releasePageURL+"tag/v1.7.0" {
					t.Fatal("valid fork release rejected", err)
				}
			} else if err == nil {
				t.Fatal("foreign or malformed release accepted")
			}
		})
	}
}
