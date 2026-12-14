package subscriptionurl

import (
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestNativeSubscriptionURLFormatsAndSingleSegmentEncoding(t *testing.T) {
	for _, prefix := range []string{"https://sub.example.test", "https://sub.example.test/prefix", "https://sub.example.test:2443/encoded%20prefix/"} {
		for _, name := range []string{"synthetic-secret", "My subscription !", "name?format=other#fragment", "literal%2Fvalue", "Проверка"} {
			links := Build(prefix, name)
			for format, value := range map[string]*string{"": links.Ordinary, "clash": links.Clash, "happ": links.Happ} {
				requireNativeURL(t, prefix, name, format, value)
			}
		}
		if !reflect.DeepEqual(Formats(prefix), []string{"ordinary", "clash", "happ"}) {
			t.Fatal("native formats differ from the implemented subscription handler")
		}
	}
}

func requireNativeURL(t *testing.T, prefix, name, format string, value *string) {
	t.Helper()
	if value == nil {
		t.Fatal("valid native subscription URL is absent")
	}
	parsed, err := url.Parse(*value)
	if err != nil {
		t.Fatal("native subscription URL cannot be parsed")
	}
	base, _ := url.Parse(prefix)
	if parsed.Scheme != "https" || parsed.Host != base.Host || parsed.Fragment != "" ||
		parsed.Path != strings.TrimSuffix(base.Path, "/")+"/"+name || parsed.Query().Get("format") != format {
		t.Fatal("native identity, public prefix or exact format changed")
	}
	if format == "" && parsed.RawQuery != "" {
		t.Fatal("ordinary URL invented an unsupported format parameter")
	}
}

func TestInvalidPublicPrefixAndUnsafeNamesProduceNoSubscriptionLinks(t *testing.T) {
	for _, prefix := range []string{"", "/relative", "http://sub.example.test/", "https://", "https://sub.example.test:0/", "https://sub.example.test:70000/", "https://sub.example.test:/", "https://sub.example.test/?token=synthetic", "https://sub.example.test/?", "https://sub.example.test/#fragment", "https://user:password@sub.example.test/", "https://sub.example.test/%0a/"} {
		if !reflect.DeepEqual(Build(prefix, "synthetic-secret"), Links{}) || len(Formats(prefix)) != 0 {
			t.Fatal("invalid public prefix produced owner links or advertised formats")
		}
	}
	for _, name := range []string{"", ".", "..", "path/segment", "path\\segment", "name\nline", string([]byte{0xff})} {
		if !reflect.DeepEqual(Build("https://sub.example.test/", name), Links{}) {
			t.Fatal("unsafe native name produced a URL")
		}
	}
}

func TestSubscriptionLinksDiagnosticRepresentationsAreRedacted(t *testing.T) {
	links := Build("https://sub.example.test/", "synthetic-secret")
	for _, value := range []string{fmt.Sprint(links), fmt.Sprintf("%+v", links), fmt.Sprintf("%#v", links)} {
		if strings.Contains(value, "synthetic-secret") || strings.Contains(value, "sub.example.test") {
			t.Fatal("diagnostic representation exposed a subscription URL")
		}
	}
}
