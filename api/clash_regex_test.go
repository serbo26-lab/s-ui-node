package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestClashRegexCompiler(t *testing.T) {
	engine := loginEngine(t)
	const path = "/api/clash/regex"
	patterns := []clashPattern{
		{Pattern: "(?i)^(?:foo|bar){1,3}$"},
		{Pattern: "^[z-a]+$"},
		{Pattern: "a{4,1}"},
		{Pattern: "(?<=foo)bar"},
		{Pattern: "a++"},
		{Pattern: "(?P<domain>example)"},
		{Pattern: "(foo)\\7"},
		{Pattern: "\\p{nonexistent}"},
		{Pattern: "(?#ignore ()foo"},
		{Pattern: "(?i)^west", Filter: true},
		{Pattern: "[z-a]", Filter: true},
	}
	body, err := json.Marshal(patterns)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"patterns": {string(body)}}
	if sessionCall(engine, path, form, nil, "").Code != http.StatusUnauthorized {
		t.Fatal("expected panel authentication")
	}
	cookie := signIntoPanel(t, engine, "admin", "admin")
	res := sessionCall(engine, path, form, cookie, "")
	msg := sessionResponse(t, res, true)
	indices, err := json.Marshal(msg.Obj)
	if err != nil || string(indices) != "[1,2,4,5,6,7,10]" || !strings.Contains(res.Header().Get("Cache-Control"), "no-store") || strings.Contains(res.Body.String(), "[z-a]") {
		t.Fatalf("unexpected compiler response %s", indices)
	}
	for _, bad := range []string{"[", "null", "[]", "[" + strings.Repeat("{},", 256) + "{}]", strings.Repeat("x", 1<<20)} {
		if sessionCall(engine, path, url.Values{"patterns": {bad}}, cookie, "").Code != http.StatusBadRequest {
			t.Fatal("expected invalid request to be rejected")
		}
	}
}
