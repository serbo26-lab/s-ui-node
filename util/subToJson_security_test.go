package util

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/logger"
	"github.com/op/go-logging"
)

const externalBody = `{"fixture":true}`

func TestMain(m *testing.M) {
	logger.InitLogger(logging.ERROR)
	os.Exit(m.Run())
}

func TestExternalSubscriptionPreservesLocalHTTPAndRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/redirect" {
			http.Redirect(writer, request, "/subscription", http.StatusFound)
			return
		}
		_, _ = writer.Write([]byte(externalBody))
	}))
	t.Cleanup(server.Close)
	for _, suffix := range []string{"/subscription", "/redirect"} {
		if GetExternalLink(server.URL+suffix) != externalBody {
			t.Fatal("an allowed local subscription stopped working", suffix)
		}
	}
}

func TestExternalSubscriptionStillRejectsUntrustedTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte(externalBody))
	}))
	t.Cleanup(server.Close)
	if GetExternalLink(server.URL) != "" {
		t.Fatal("an untrusted TLS subscription was accepted")
	}
}

func TestExternalSubscriptionWarningsKeepSourcePrivate(t *testing.T) {
	const marker = "private-fixture-query"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/unavailable":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"outbounds":[{"type":"socks"}]}`))
		case "/large":
			_, _ = w.Write(make([]byte, maxExternalBody))
		case "/broken":
			w.Header().Set("Content-Length", "20")
			_, _ = w.Write([]byte("short"))
		case "/invalid":
			_, _ = w.Write([]byte(`{"outbounds":}`))
		case "/missing":
			_, _ = w.Write([]byte(externalBody))
		}
	}))
	t.Cleanup(server.Close)
	for _, path := range []string{"/large", "/broken", "/invalid", "/missing", "/unavailable", "/closed"} {
		if path == "/closed" {
			server.Close()
		}
		if result, err := GetExternalSub(server.URL + path + "?ref=" + marker); err == nil || result != nil {
			t.Errorf("%s: expected an explicit failure", path)
		}
		logs := logger.GetLogs(1, "WARNING")
		if len(logs) == 0 || !strings.Contains(logs[0], "sub:") ||
			strings.Contains(logs[0], marker) || strings.Contains(logs[0], server.URL) {
			t.Errorf("%s: expected a warning without the subscription address", path)
		}
	}
}
