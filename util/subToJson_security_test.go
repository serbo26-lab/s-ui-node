package util

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExternalSubscriptionPreservesLocalHTTPAndRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/redirect" {
			http.Redirect(writer, request, "/subscription", http.StatusFound)
			return
		}
		_, _ = writer.Write([]byte("fixture-subscription"))
	}))
	t.Cleanup(server.Close)
	for _, suffix := range []string{"/subscription", "/redirect"} {
		if result := GetExternalLink(server.URL + suffix); result != "fixture-subscription" {
			t.Fatal("an allowed local subscription stopped working", suffix)
		}
	}
}

func TestExternalSubscriptionStillRejectsUntrustedTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte("fixture-subscription"))
	}))
	t.Cleanup(server.Close)
	if result := GetExternalLink(server.URL); result != "" {
		t.Fatal("an untrusted TLS subscription was accepted")
	}
}
