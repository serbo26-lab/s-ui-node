package api

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSubscriptionHost(t *testing.T) {
	for input, want := range map[string]string{"[2001:db8::1]": "[2001:db8::1]", "[2001:db8::1]:8080": "[2001:db8::1]", "example.test:8080": "example.test", "192.0.2.1": "192.0.2.1"} {
		if got := getHostname(&gin.Context{Request: &http.Request{Host: input}}); got != want {
			t.Errorf("%s => %q, want %q", input, got, want)
		}
	}
}
