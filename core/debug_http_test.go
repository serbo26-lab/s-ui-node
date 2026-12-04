package core

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sagernet/sing-box/option"
)

func TestDebugProfileRedirectIsLocal(t *testing.T) {
	for _, target := range []string{"/debug/pprof", "//example.test", "/%2f%2fexample.test"} {
		t.Run(target, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, target, nil)
			response := httptest.NewRecorder()
			debugProfileIndex(response, request)
			if response.Code != http.StatusMovedPermanently || response.Header().Get("Location") != "/debug/pprof/" {
				t.Fatal("unexpected profile redirect", response.Code, response.Header().Get("Location"))
			}
		})
	}
}

func TestDebugProfileIndexRemainsAvailable(t *testing.T) {
	response := httptest.NewRecorder()
	debugProfileIndex(response, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
	if response.Code != http.StatusOK {
		t.Fatal("profile index is unavailable", response.Code)
	}
}

func TestDebugHTTPRemainsDisabledByDefault(t *testing.T) {
	server, err := startDebugHTTPServer(option.DebugOptions{})
	if err != nil || server != nil {
		t.Fatal("default options started a debug server", err)
	}
}
