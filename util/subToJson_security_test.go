package util

import (
	"net/http"
	"net/http/httptest"
	"os"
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
