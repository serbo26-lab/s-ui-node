package sub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/service"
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
	if !strings.Contains(body, "Добавить в") || !strings.Contains(body, `"`+kind+`"`) || strings.Contains(body, "regression-real") || strings.Contains(body, "ZgotmplZ") {
		t.Fatal("unsafe or incomplete template")
	}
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
