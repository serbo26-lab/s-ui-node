package sub

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/service"
	"github.com/skip2/go-qrcode"
)

func TestImportPages(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	engine, base := antiProbingSubEngine(t)
	fetch := func(method, client, format string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(method, base+client+"?format="+format, nil))
		return w
	}
	for _, kind := range []string{"clash", "happ"} {
		format := "import-" + kind
		checkUnavailableImports(t, fetch, format)
		head := fetch(http.MethodHead, "regression-real", format)
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Disposition") != "" {
			t.Fatal("unexpected HEAD response")
		}
		w := fetch(http.MethodGet, "regression-real", format)
		checkImportResponse(t, w, kind)
	}
}

func checkUnavailableImports(t *testing.T, fetch func(string, string, string) *httptest.ResponseRecorder, format string) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, bad := range []string{"regression-off", "absent"} {
			w := fetch(method, bad, format)
			if w.Code != 400 || w.Body.String() != "Error!" {
				t.Fatal("unavailable client received an import page")
			}
		}
	}
}

func checkImportResponse(t *testing.T, w *httptest.ResponseRecorder, kind string) {
	t.Helper()
	h := w.Header()
	if w.Code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "text/html") || h.Get("Content-Disposition") != "" || h.Get("Subscription-Userinfo") != "" {
		t.Fatal("unexpected page metadata")
	}
	if !strings.Contains(h.Get("Cache-Control"), "no-store") || h.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(h.Get("Content-Security-Policy"), "script-src 'nonce-") {
		t.Fatal("missing privacy headers")
	}
	body := w.Body.String()
	if !strings.Contains(body, "Add to") || !strings.Contains(body, `"`+kind+`"`) || strings.Contains(body, "regression-real") || strings.Contains(body, "ZgotmplZ") {
		t.Fatal("unsafe or incomplete template")
	}
}

func TestImportSubscriptionQR(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	saveImportSettings(t, map[string]string{"subShadowrocket": "false"})
	engine, base := antiProbingSubEngine(t)
	for _, kind := range []string{"clash", "happ"} {
		link := "https://sub.example.test:8443" + base + "regression-real"
		request := httptest.NewRequest(http.MethodGet, link+"?format=import-"+kind+"&redirect=unused.invalid", nil)
		request.Header.Set("X-Forwarded-Host", "unused.invalid")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, request)
		checkImportResponse(t, w, kind)
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "img-src data:") {
			t.Fatal("inline QR image blocked")
		}
		png, err := qrcode.Encode(link+"?format="+kind, qrcode.Medium, 300)
		if err != nil {
			t.Fatal(err)
		}
		checkDownloadLabels(t, w.Body.String(), []string{
			"Show QR code", "Hide QR code", base64.StdEncoding.EncodeToString(png),
		}, []string{"unused.invalid", "shadowrocket://"})
	}
}

func TestImportQRProxy(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://internal.invalid/sub/a%2Bb?format=import-clash&extra=1", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	codes := importQRCodes(req, "https://public.invalid/mount/sub/", "clash")
	for _, base := range []string{"https://internal.invalid/sub/", "https://public.invalid/mount/sub/"} {
		address := base + "a%2Bb?format=clash"
		key := base64.StdEncoding.EncodeToString([]byte(address))
		if codes[key] == "" || codes[key] != subscriptionQR(address) {
			t.Error("QR did not preserve the escaped path and ordinary format")
		}
	}
}

func TestImportQRUnavailable(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/"+strings.Repeat("a", 4096), nil)
	view := importView{Format: "happ", Text: importLanguage("en", "Happ"), QR: importQRCodes(req, "", "happ")}
	var body strings.Builder
	if err := importTemplate.Execute(&body, view); err != nil {
		t.Fatal(err)
	}
	checkDownloadLabels(t, body.String(), []string{`id="openApp"`, `id="copy"`}, []string{`id="subscriptionQR"`})
}

func TestImportCatalogUpdate(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	engine, base := antiProbingSubEngine(t)
	page := func(kind string) string {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, base+"regression-real?format=import-"+kind, nil))
		return w.Body.String()
	}
	settings := &service.SettingService{}
	all, err := settings.GetAllSetting()
	if err != nil {
		t.Fatal(err)
	}
	var apps map[string]map[string]string
	if err = json.Unmarshal([]byte((*all)["subImportApps"]), &apps); err != nil {
		t.Fatal(err)
	}
	save := func(link string) error {
		apps["clash"]["android"] = link
		value, _ := json.Marshal(apps)
		patch, _ := json.Marshal(map[string]string{"subImportApps": string(value)})
		return settings.Save(database.GetDB(), patch)
	}
	if save("javascript:void(0)") == nil {
		t.Fatal("accepted non-HTTPS download")
	}
	const link = "https://downloads.example.test/stable.apk"
	if err = save(link); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page("clash"), link) {
		t.Fatal("updated link missing")
	}
	if strings.Contains(page("happ"), link) {
		t.Fatal("mixed catalogs")
	}
}

func saveImportSettings(t *testing.T, data map[string]string) {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	settings := service.SettingService{}
	if err := settings.Save(database.GetDB(), raw); err != nil {
		t.Fatal(err)
	}
}

func TestImportPolicyAndHeaders(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	saveImportSettings(t, map[string]string{"subCustomHeaders": "X-Test-Only: normal", "subShowInfo": "true"})
	engine, base := antiProbingSubEngine(t)
	get := func(format string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, base+"regression-real?format="+format, nil))
		return w
	}
	settings := &service.SettingService{}
	all, err := settings.GetAllSetting()
	if err != nil {
		t.Fatal(err)
	}
	var apps map[string]map[string]any
	if err = json.Unmarshal([]byte((*all)["subImportApps"]), &apps); err != nil {
		t.Fatal(err)
	}
	apps["clash"]["disabled"] = true
	raw, _ := json.Marshal(apps)
	saveImportSettings(t, map[string]string{"subImportApps": string(raw)})
	if strings.Join(settings.ImportFormats(), ",") != "happ" || get("import-clash").Code != 400 {
		t.Fatal("disabled app advertised or served")
	}
	page := get("import-happ")
	if page.Code != 200 || page.Header().Get("X-Test-Only") != "" || page.Header().Get("Subscription-Userinfo") != "" {
		t.Fatal("import header isolation failed")
	}
	saveImportSettings(t, map[string]string{"subImportEnabled": "false"})
	if len(settings.ImportFormats()) != 0 || get("import-happ").Code != 400 {
		t.Fatal("global switch did not disable imports")
	}
	normal := get("happ")
	if normal.Code != 200 || normal.Header().Get("X-Test-Only") != "normal" || normal.Header().Get("Subscription-Userinfo") == "" {
		t.Fatal("ordinary headers lost")
	}
	saveImportSettings(t, map[string]string{"subImportEnabled": "true"})
	if strings.Join(settings.ImportFormats(), ",") != "happ" {
		t.Fatal("per-app preference lost")
	}
}

func TestImportDownloadVisibility(t *testing.T) {
	const store = "https://store.example.test/app"
	for _, tc := range []struct {
		name  string
		links service.ImportApp
		want  []string
		omit  []string
	}{
		{"Apple only", service.ImportApp{IOS: store, MacOS: store}, []string{">iOS<", ">macOS<"}, []string{">Linux<", ">Android<", ">Windows<", "Другие версии"}},
		{"No platforms", service.ImportApp{US: store}, []string{"id=\"openApp\"", "id=\"copy\""}, []string{"<aside>", store}},
		{"One region", service.ImportApp{IOS: store, KZ: store}, []string{">Казахстан<"}, []string{">США<", " или "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf strings.Builder
			if err := importTemplate.Execute(&buf, importView{ImportApp: tc.links, Text: importLanguage("ru", "Happ"), Format: "happ"}); err != nil {
				t.Fatal(err)
			}
			checkDownloadLabels(t, buf.String(), tc.want, tc.omit)
		})
	}
}

func checkDownloadLabels(t *testing.T, body string, want, omit []string) {
	t.Helper()
	for _, label := range want {
		if !strings.Contains(body, label) {
			t.Errorf("missing %q", label)
		}
	}
	for _, label := range omit {
		if strings.Contains(body, label) {
			t.Errorf("unexpected %q", label)
		}
	}
}

func TestImportLanguages(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	engine, base := antiProbingSubEngine(t)
	for header, want := range map[string]string{
		"": "en", "de-DE": "en", "vi-VN": "vi", "fa-IR": "fa", "en;q=0.3,ru-RU;q=0.9": "ru", "zh-CN": "zh-Hans", "zh-TW": "zh-Hant",
	} {
		req := httptest.NewRequest(http.MethodGet, base+"regression-real?format=import-clash", nil)
		req.Header.Set("Accept-Language", header)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		body := w.Body.String()
		labels := importLanguage(header, "Clash Mi")
		for _, label := range []string{labels.ShowQR, labels.HideQR, labels.QRAlt} {
			if label == "" || !strings.Contains(body, label) {
				t.Errorf("missing QR translation for %q", want)
			}
		}
		if w.Header().Get("Content-Language") != want || !strings.Contains(body, `lang="`+want+`"`) ||
			strings.Contains(body, `dir="rtl"`) != (want == "fa") || !strings.Contains(body, "Clash Mi") || strings.Contains(body, "ZgotmplZ") {
			t.Errorf("wrong import localization for %q: %s", header, w.Header().Get("Content-Language"))
		}
	}
}
