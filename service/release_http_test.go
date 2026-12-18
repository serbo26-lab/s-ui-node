package service

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestReleaseRedirectPolicy(t *testing.T) {
	client := releaseHTTPClient(time.Minute)
	for _, test := range []struct {
		target  string
		hops    int
		allowed bool
	}{
		{releasePageURL + "latest", 1, true},
		{latestReleaseURL, 1, true},
		{"https://release-assets.githubusercontent.com/download?sig=example", 2, true},
		{"http://github.com/download", 1, false},
		{"https://github.com.example.org/download", 1, false},
		{"https://user@github.com/download", 1, false},
		{"https://github.com:8443/download", 1, false},
		{"https://example.org/file", 2, false},
		{"https://github.com/other/project/releases/download/v1/panel", 1, false},
		{"https://api.github.com/repos/other/project/releases/latest", 1, false},
		{releasePageURL + "../../other", 1, false},
		{latestReleaseURL, 10, false},
	} {
		req, err := http.NewRequest(http.MethodGet, test.target, nil)
		if err != nil {
			t.Fatal(err)
		}
		err = client.CheckRedirect(req, make([]*http.Request, test.hops))
		if (err == nil) != test.allowed {
			t.Errorf("wrong redirect decision for %s after %d hops", req.URL.Host, test.hops)
		}
	}
}

func TestReleaseMetadataMustMatchSelectedTag(t *testing.T) {
	for _, body := range []string{
		`{"tag_name":"v1.6.11","html_url":"` + releasePageURL + `tag/v1.6.10"}`,
		`{"tag_name":"../other","html_url":"` + releasePageURL + `tag/../other"}`,
		`{"tag_name":"v1.6.11","html_url":"` + releasePageURL + `tag/v1.6.11","prerelease":true}`,
		`{"tag_name":"v1.6.11","html_url":"` + releasePageURL + `tag/v1.6.11","draft":true}`,
	} {
		if _, _, err := decodeLatestRelease(strings.NewReader(body)); err == nil {
			t.Error("accepted inconsistent release metadata")
		}
	}
}
