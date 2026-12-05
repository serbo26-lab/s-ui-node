package api

import (
	"bytes"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type clashHTTPTest struct {
	t      *testing.T
	server *httptest.Server
	client *http.Client
}

func newClashHTTPTest(t *testing.T, engine *gin.Engine) *clashHTTPTest {
	t.Helper()
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	client := server.Client()
	var err error
	client.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &clashHTTPTest{t: t, server: server, client: client}
}

func (test *clashHTTPTest) login() {
	test.t.Helper()
	form := url.Values{"user": {"admin"}, "pass": {"admin"}}
	req, err := http.NewRequest("POST", test.server.URL+"/api/login", strings.NewReader(form.Encode()))
	if err != nil {
		test.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", test.server.URL)
	response, err := test.client.Do(req)
	if err != nil {
		test.t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		test.t.Fatalf("login status %d", response.StatusCode)
	}
}

func (test *clashHTTPTest) post(path string, data []byte) (int, http.Header, []byte) {
	test.t.Helper()
	req, err := http.NewRequest("POST", test.server.URL+"/api/"+path, bytes.NewReader(data))
	if err != nil {
		test.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", test.server.URL)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	response, err := test.client.Do(req)
	if err != nil {
		test.t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		test.t.Fatal(err)
	}
	return response.StatusCode, response.Header, body
}
