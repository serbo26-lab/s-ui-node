package sub

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/service"
)

const sampleHappProfile = `{"Name":"Проверка профиля <rules>","GlobalProxy":"true","RouteOrder":"block-proxy-direct","RemoteDNSType":"DoH","RemoteDNSDomain":"https://dns.example.test/query","RemoteDNSIP":"192.0.2.1","DomesticDNSType":"DoU","DomesticDNSDomain":"","DomesticDNSIP":"192.0.2.2","Geoipurl":"","Geositeurl":"","LastUpdated":"","DnsHosts":{},"DirectSites":["domain:example.test"],"DirectIp":["geoip:sample"],"ProxySites":[],"ProxyIp":["2001:db8::/32"],"BlockSites":[],"BlockIp":[],"DomainStrategy":"IPIfNonMatch","FakeDNS":"false","UseChunkFiles":"true"}`

func TestHappRoutingPublication(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	engine, base := antiProbingSubEngine(t)
	fetch := func(method, client, format string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(method, base+client+"?format="+format, nil))
		return w
	}
	page := func(kind string) string { return fetch(http.MethodGet, "regression-real", kind).Body.String() }
	const install = "import-happ"
	const autoOpen = `window.addEventListener("load"`
	const deep = "happ://routing/onadd/"
	const setting = service.HappRoutingSetting
	ordinary := page("happ")
	checkDownloadLabels(t, page(install), []string{autoOpen}, nil)
	if page(happFile) != "Error!" || strings.Contains(page(install), deep) {
		t.Fatal("published rules by default")
	}
	enabled := `{"enabled":true,"profile":` + sampleHappProfile + "}"
	saveImportSettings(t, map[string]string{setting: enabled, "subShadowrocket": "false"})
	file := fetch(http.MethodGet, "regression-real", happFile)
	checkHappFile(t, file)
	html := page(install)
	checkHappDeepLink(t, html, file.Body.Bytes())
	checkDownloadLabels(t, html, []string{
		"?format=happ-routing", `id="copy"`, `id="subscriptionQR"`, `id="openApp"`,
		`id="installRules"`, `id="copyRules"`, "location.assign(rulesLink)", "copyLink(rulesLink,",
	}, []string{"<rules>", "ZgotmplZ", autoOpen, "did not open automatically"})
	checkDownloadLabels(t, page("import-clash"), []string{autoOpen}, []string{deep})
	if page("happ") != ordinary {
		t.Fatal("routing affected other subscriptions")
	}
	checkHappFileAccess(t, fetch)
	saveImportSettings(t, map[string]string{setting: strings.Replace(enabled, "true", "false", 1)})
	if page(happFile) != "Error!" || strings.Contains(page(install), deep) {
		t.Fatal("disabled profile still published")
	}
	saveImportSettings(t, map[string]string{setting: enabled, "subImportEnabled": "false"})
	if page(happFile) != "Error!" || page(install) != "Error!" {
		t.Fatal("disabled quick import still published")
	}
}

func checkHappDeepLink(t *testing.T, html string, profile []byte) {
	t.Helper()
	_, rest, found := strings.Cut(html, `const rulesLink = "happ://routing/onadd/`)
	payload, _, closed := strings.Cut(rest, `";`)
	if !found || !closed {
		t.Fatal("missing routing link for install and copy")
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err != nil || !bytes.Equal(decoded, profile) {
		t.Fatal("Happ expects a standard Base64 encoding of the downloaded routing profile")
	}
	if !strings.Contains(payload, "/") || !strings.Contains(payload, "+") || !strings.HasSuffix(payload, "=") {
		t.Fatal("fixture must exercise both alphabet differences and padding")
	}
}

func checkHappFileAccess(t *testing.T, fetch func(string, string, string) *httptest.ResponseRecorder) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, client := range []string{"regression-off", "absent"} {
			if fetch(method, client, happFile).Code != http.StatusBadRequest {
				t.Fatal("rules exposed for unavailable client")
			}
		}
	}
	head := fetch(http.MethodHead, "regression-real", happFile)
	if head.Code != 200 || head.Body.Len() != 0 {
		t.Fatal("unexpected HEAD response")
	}
}

func checkHappFile(t *testing.T, file *httptest.ResponseRecorder) {
	t.Helper()
	if file.Code != 200 || !strings.Contains(file.Header().Get("Content-Disposition"), "happ-routing.json") || !strings.Contains(file.Header().Get("Cache-Control"), "no-store") || file.Header().Get("Profile-Title") != "" {
		t.Fatal("unexpected file headers")
	}
	for _, key := range []string{"Geoipurl", "Geositeurl", "LastUpdated"} {
		if strings.Contains(file.Body.String(), key) {
			t.Fatalf("unexpected override of the Happ default: %s", key)
		}
	}
	var profile service.HappProfile
	if json.Unmarshal(file.Body.Bytes(), &profile) != nil || profile.Name != "Проверка профиля <rules>" || profile.DomesticDNSDomain == nil || strings.Contains(file.Body.String(), `"enabled"`) {
		t.Fatal("expected standalone profile")
	}
}

func TestHappRoutingPreservesCustomSource(t *testing.T) {
	antiProbingDB(t)
	var settings service.SettingService
	source := "https://data.example.test/custom.dat"
	profile := strings.Replace(sampleHappProfile, `"Geositeurl":""`, `"Geositeurl":"`+source+`"`, 1)
	saveImportSettings(t, map[string]string{service.HappRoutingSetting: `{"enabled":true,"profile":` + profile + "}"})
	published := settings.PublishedHappProfile()
	if published == nil || published.Geositeurl != source || published.Geoipurl != "" {
		t.Fatal("changed the configured database URLs")
	}
}

func TestHappExactHost(t *testing.T) {
	antiProbingDB(t)
	var settings service.SettingService
	source := strings.Replace(sampleHappProfile, "domain:example.test", "full:cdn.example.test", 1)
	saveImportSettings(t, map[string]string{service.HappRoutingSetting: `{"enabled":true,"profile":` + source + "}"})
	profile := settings.PublishedHappProfile()
	if profile == nil || len(profile.DirectSites) != 1 || profile.DirectSites[0] != "full:cdn.example.test" {
		t.Fatal("exact host must stay exact in the published profile")
	}
}

func TestHappRoutingRejectsInvalidSettings(t *testing.T) {
	antiProbingDB(t)
	var settings service.SettingService
	for _, profile := range []string{
		"{}", sampleHappProfile + "{}",
		strings.Replace(sampleHappProfile, "block-proxy-direct", "block-block-direct", 1),
		strings.Replace(sampleHappProfile, "https://", "file://", 1),
		strings.Replace(sampleHappProfile, "domain:example.test", "full:", 1),
		strings.Replace(sampleHappProfile, "domain:example.test", "full:cdn.example.test/path", 1),
		strings.Replace(sampleHappProfile, "geoip:sample", "full:cdn.example.test", 1),
		strings.Replace(sampleHappProfile, "geoip:sample", "geosite:sample", 1),
		strings.Replace(sampleHappProfile, "2001:db8::/32", "2001:db8::/130", 1),
		strings.Replace(sampleHappProfile, "DomainStrategy", "Unknown", 1),
		strings.Replace(sampleHappProfile, "Проверка", strings.Repeat("x", 65536), 1),
	} {
		raw, _ := json.Marshal(map[string]string{service.HappRoutingSetting: `{"enabled":true,"profile":` + profile + "}"})
		if err := settings.Save(database.GetDB(), raw); err == nil {
			t.Error("accepted invalid routing profile")
		}
	}
}
