package util

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestExternalLinkExactRejectsRedirects(t *testing.T) {
	var targetReads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/direct":
			_, _ = w.Write([]byte(externalBody))
		case "/large":
			_, _ = w.Write(make([]byte, maxExternalBody))
		case "/redirect":
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
		case "/other":
			targetReads.Add(1)
			_, _ = w.Write([]byte(externalBody))
		}
	}))
	t.Cleanup(server.Close)
	if GetExternalLinkExact(server.URL+"/direct") != externalBody || GetExternalLinkExact(server.URL+"/large") != "" {
		t.Fatal("exact fetch changed the body policy")
	}
	if GetExternalLinkExact(server.URL+"/redirect") != "" || targetReads.Load() != 0 {
		t.Fatal("exact fetch followed a redirect")
	}
	if GetExternalLink(server.URL+"/redirect") != externalBody || targetReads.Load() != 1 {
		t.Fatal("ordinary subscription redirect changed")
	}
}

func TestExternalLinkExactIsolatesInFlightRedirect(t *testing.T) {
	entered, release := make(chan struct{}, 2), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/source" {
			http.Redirect(w, r, "/target", http.StatusFound)
			return
		}
		entered <- struct{}{}
		<-release
		_, _ = w.Write([]byte(externalBody))
	}))
	t.Cleanup(server.Close)
	url := server.URL + "/source"
	normal := make(chan string, 1)
	go func() { normal <- GetExternalLink(url) }()
	t.Cleanup(func() {
		close(release)
		if <-normal != externalBody {
			t.Error("concurrent ordinary fetch did not receive target")
		}
	})
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("ordinary redirect did not start")
	}
	exact := make(chan string, 1)
	go func() { exact <- GetExternalLinkExact(url) }()
	select {
	case got := <-exact:
		if got != "" {
			t.Fatal("exact fetch used redirected content")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("exact fetch joined ordinary singleflight")
	}
}
