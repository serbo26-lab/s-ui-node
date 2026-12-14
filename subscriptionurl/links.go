// Package subscriptionurl builds native subscription URLs from an explicit
// panel-owned public prefix. It never uses an HTTP Host header or probes a host.
package subscriptionurl

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Links struct {
	Ordinary *string `json:"ordinary"`
	Clash    *string `json:"clash"`
	Happ     *string `json:"happ"`
}

func (Links) String() string   { return "subscription links [redacted]" }
func (Links) GoString() string { return "subscription links [redacted]" }

func publicBase(value string) *url.URL {
	base, err := url.Parse(value)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil ||
		base.RawQuery != "" || base.ForceQuery || base.Fragment != "" || base.Opaque != "" ||
		strings.HasSuffix(base.Host, ":") || strings.IndexFunc(base.Path, unicode.IsControl) >= 0 {
		return nil
	}
	if port := base.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return nil
		}
	}
	return base
}

func Formats(value string) []string {
	if publicBase(value) == nil {
		return []string{}
	}
	return []string{"ordinary", "clash", "happ"}
}

// Build uses the native /:subid route and its explicit format=clash/happ query.
// The ordinary URL retains the native User-Agent negotiation, with no format key.
func Build(value, name string) Links {
	base := publicBase(value)
	if base == nil || name == "" || name == "." || name == ".." || !utf8.ValidString(name) ||
		strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return Links{}
	}
	prefix := base.Path
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	escaped := base.EscapedPath()
	if !strings.HasSuffix(escaped, "/") {
		escaped += "/"
	}
	base.Path, base.RawPath = prefix+name, escaped+url.PathEscape(name)
	ordinary := base.String()
	base.RawQuery = "format=clash"
	clash := base.String()
	base.RawQuery = "format=happ"
	happ := base.String()
	return Links{Ordinary: &ordinary, Clash: &clash, Happ: &happ}
}
