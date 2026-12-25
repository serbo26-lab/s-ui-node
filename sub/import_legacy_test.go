package sub

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
)

func TestImportLegacyPages(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	engine, base := antiProbingSubEngine(t)
	settings := &service.SettingService{}
	_, err := settings.GetAllSetting()
	srTestOK(t, err)
	const legacy = `{"clash":{"launch":"clashmi://install-config?url={encoded}","more":"https://example.invalid/release/{channel}"},"happ":{"launch":"happ://add/{url}","linux":"https://example.invalid/happ?q=<tag>\"%20"}}`
	db := database.GetDB()
	seed := func(raw string) {
		t.Helper()
		r := db.Model(&model.Setting{}).Where("key = ?", "subImportApps").Update("value", raw)
		srTestOK(t, r.Error)
		if r.RowsAffected != 1 {
			t.Fatal("missing import catalog fixture")
		}
	}
	seed(legacy)
	if got := settings.ImportFormats(); !slices.Equal(got, []string{"clash", "happ"}) {
		t.Errorf("legacy formats %v, want Clash Mi and Happ", got)
	}
	for kind, want := range map[string]string{"clash": "/release/%7Bchannel%7D", "happ": "/happ?q=%3Ctag%3E%22%20"} {
		t.Run(kind, func(t *testing.T) {
			path := base + "regression-real?format=import-" + kind
			checkImportStatus(t, engine, path, 200)
			body := srRequest(engine, "GET", path).Body.String()
			if !strings.Contains(body, want) || strings.Contains(body, "ZgotmplZ") {
				t.Errorf("missing escaped download %q", want)
			}
		})
	}
	save := func(raw string) error {
		patch, err := json.Marshal(map[string]string{"subImportApps": raw})
		srTestOK(t, err)
		return settings.Save(db, patch)
	}
	if save(strings.Replace(legacy, "{channel}", "{other}", 1)) == nil {
		t.Error("new raw placeholders were accepted")
	}
	all, err := settings.GetAllSetting()
	srTestOK(t, err)
	if (*all)["subImportApps"] != legacy {
		t.Fatal("a read or rejected save changed the stored catalog")
	}
	const third = `,"shadowrocket":{"launch":"shadowrocket://add/{url}"}}`
	for _, bad := range []string{
		strings.TrimSuffix(legacy, "}") + third,
		strings.Replace(legacy, "/release", "/bad%", 1),
		strings.Replace(legacy, "https://", "http://", 1),
		strings.Replace(legacy, "happ://add/", "happ://other/", 1),
	} {
		seed(bad)
		if _, err := settings.EnabledImportApps(); err == nil {
			t.Error("invalid or non-legacy catalog accepted")
		}
	}
	seed(legacy)
	fixed := strings.NewReplacer("{channel}", "%7Bchannel%7D", `<tag>\"`, "%3Ctag%3E%22").Replace(legacy)
	srTestOK(t, save(fixed))
	srTestOK(t, save(strings.TrimSuffix(fixed, "}")+third))
}
