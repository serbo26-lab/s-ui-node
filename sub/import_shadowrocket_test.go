package sub

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
)

const oldImportCatalog = `{"clash":{"launch":"clashmi://install-config?url={encoded}","disabled":true},"happ":{"launch":"happ://add/{url}","linux":"https://legacy.invalid/app"}}`
const junePattern = "shadowrocket://add/sub://{base64}?remarks={remarks}"

func importSRURL(info ShadowrocketInfo) string {
	return strings.TrimSuffix(info.Servers, "shadowrocket") + "import-shadowrocket"
}

func checkImportStatus(t *testing.T, engine http.Handler, address string, want int) {
	t.Helper()
	for _, method := range []string{"GET", "HEAD"} {
		res := srRequest(engine, method, address)
		if res.Code != want || (want == 400 && res.Body.String() != "Error!") {
			t.Fatalf("%s import returned %d, want %d", method, res.Code, want)
		}
		if res.Header().Get("Profile-Title") != "" || res.Header().Get("Subscription-Userinfo") != "" || res.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("import header isolation failed")
		}
		if want == 200 && (method == "HEAD") != (res.Body.Len() == 0) {
			t.Fatal("unexpected import body")
		}
	}
}

func TestImportShadowrocketSwitches(t *testing.T) {
	client, engine := srAssignedClient(t)
	srAssignLinks(t, client, Link{Type: "external", Uri: srTestHY2})
	cfg := &service.SettingService{}
	info := ShadowrocketPreview(client.Id)
	yaml, rules := srRead(t, engine, info.Servers), srRead(t, engine, info.Rules)
	check := func(want int, formats ...string) {
		t.Helper()
		if !slices.Equal(cfg.ImportFormats(), formats) {
			t.Errorf("available imports %v, want %v", cfg.ImportFormats(), formats)
		}
		checkImportStatus(t, engine, info.Install, want)
		checkImportStatus(t, engine, importSRURL(info), want)
		next := ShadowrocketPreview(client.Id)
		if (next.Install != "") != (want == 200) || next.Servers != info.Servers || next.Rules != info.Rules || srRead(t, engine, next.Servers) != yaml || srRead(t, engine, next.Rules) != rules {
			t.Fatal("quick import toggle affected manual links or refresh")
		}
	}
	check(200, "clash", "happ", "shadowrocket")
	srSave(t, map[string]string{"subImportEnabled": "false"})
	check(400)
	srSave(t, map[string]string{"subImportEnabled": "true", "subImportApps": oldImportCatalog})
	check(200, "happ", "shadowrocket")
	// A switch and custom downloads must survive a save by a two-app editor.
	var cat map[string]map[string]any
	srTestOK(t, json.Unmarshal([]byte(oldImportCatalog), &cat))
	cat["shadowrocket"] = map[string]any{"launch": junePattern, "ios": "https://ios.invalid/store", "disabled": true}
	encoded, err := json.Marshal(cat)
	srTestOK(t, err)
	srSave(t, map[string]string{"subImportApps": string(encoded)})
	check(400, "happ")
	srSave(t, map[string]string{"subImportApps": strings.Replace(oldImportCatalog, "legacy.invalid", "new.invalid", 1)})
	check(400, "happ")
	settings, err := cfg.GetAllSetting()
	srTestOK(t, err)
	stored := (*settings)["subImportApps"]
	if !strings.Contains(stored, "ios.invalid") || !strings.Contains(stored, "new.invalid") {
		t.Fatal("old editor lost an app preference")
	}
	srSave(t, map[string]string{"subImportApps": service.DefaultImportApps()})
	check(200, "clash", "happ", "shadowrocket")
	srSave(t, map[string]string{"subShadowrocket": "false"})
	srAssertDenied(t, engine, info)
	checkImportStatus(t, engine, importSRURL(info), 400)
	if !slices.Equal(cfg.ImportFormats(), []string{"clash", "happ"}) {
		t.Fatal("publication affected unrelated imports")
	}
}

func TestImportShadowrocketAccess(t *testing.T) {
	client, engine := srAssignedClient(t)
	info := ShadowrocketPreview(client.Id)
	for _, patch := range []map[string]any{{"enable": false}, {"expiry": time.Now().Unix()}, {"volume": 4, "up": 1, "down": 3}} {
		srTestOK(t, database.GetDB().Model(&client).Updates(patch).Error)
		for _, kind := range []string{"import-happ", "import-clash", "import-shadowrocket"} {
			checkImportStatus(t, engine, strings.TrimSuffix(info.Servers, "shadowrocket")+kind, 400)
		}
		checkImportStatus(t, engine, info.Install, 400)
		srTestOK(t, database.GetDB().Model(&client).Updates(map[string]any{"enable": true, "expiry": 0, "volume": 0, "up": 0, "down": 0}).Error)
	}
}

func TestImportShadowrocketInvalidCatalog(t *testing.T) {
	client, engine := srAssignedClient(t)
	info := ShadowrocketPreview(client.Id)
	srSave(t, map[string]string{"subImportApps": oldImportCatalog})
	r := database.GetDB().Model(&model.Setting{}).Where("key = ?", "subImportApps").Update("value", "{}")
	srTestOK(t, r.Error)
	if r.RowsAffected != 1 {
		t.Fatal("missing catalog fixture")
	}
	checkImportStatus(t, engine, info.Install, 400)
	checkImportStatus(t, engine, importSRURL(info), 400)
	srRead(t, engine, info.Servers)
	srRead(t, engine, info.Rules)
}

func TestImportShadowrocketLaunch(t *testing.T) {
	client, engine := srAssignedClient(t)
	srTestOK(t, database.GetDB().Model(&client).Update("remark", srSampleTitle).Error)
	var cat map[string]map[string]any
	srTestOK(t, json.Unmarshal([]byte(oldImportCatalog), &cat))
	cat["shadowrocket"] = map[string]any{"launch": junePattern, "ios": "https://store.invalid/demo", "kz": "https://store.invalid/region"}
	data, err := json.Marshal(cat)
	srTestOK(t, err)
	srSave(t, map[string]string{"subImportApps": string(data)})
	info := ShadowrocketPreview(client.Id)
	srCheckTitle(t, srRequest(engine, "GET", info.Servers).Header(), srSampleTitle)
	var previous string
	for _, path := range []string{info.Install + "?extra=untrusted.invalid", importSRURL(info) + "&extra=untrusted.invalid"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Accept-Language", "en;q=0.1,ru-RU;q=0.9")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		h := w.Header()
		policy := h.Get("Content-Security-Policy")
		if policy == previous || h.Get("Content-Language") != "ru" || !strings.Contains(policy, "script-src 'nonce-") || !strings.Contains(policy, "img-src data:") || !strings.Contains(policy, "frame-ancestors 'none'") {
			t.Fatal("lost localization, nonce or privacy policy")
		}
		previous = policy
		checkDownloadLabels(t, w.Body.String(), []string{"https://store.invalid/demo", "https://store.invalid/region", "Казахстан", "shadowrocket://add/sub://", base64.StdEncoding.EncodeToString([]byte(info.Servers)), "encodeURIComponent", "shadowrocket://config/add/", `rel="noopener noreferrer"`}, []string{"legacy.invalid", "untrusted.invalid", "ZgotmplZ"})
	}
}

func TestImportShadowrocketSharesPanelInstallPresentation(t *testing.T) {
	client, engine := srAssignedClient(t)
	srAssignLinks(t, client, Link{Type: "external", Uri: srTestHY2})
	info := ShadowrocketPreview(client.Id)
	standard := srRequest(engine, http.MethodGet, strings.TrimSuffix(info.Servers, "shadowrocket")+"import-clash")
	twoStep := srRequest(engine, http.MethodGet, info.Install)
	for _, response := range []*httptest.ResponseRecorder{standard, twoStep} {
		if response.Code != http.StatusOK {
			t.Fatalf("installation page status %d", response.Code)
		}
		checkDownloadLabels(t, response.Body.String(), []string{
			`class="art"`, "background:#176bef", "height:52px", "border-radius:26px",
		}, nil)
	}
	checkDownloadLabels(t, twoStep.Body.String(), []string{
		`id="checked"`, `id="add-rules" disabled`, `class="sr-step"`,
		"Add the subscription first, then the configuration.", "Open Shadowrocket", "Copy link",
	}, []string{"--accent:#006854", "Opening the app does not confirm import", "S-UI Nodes</title>"})
}
