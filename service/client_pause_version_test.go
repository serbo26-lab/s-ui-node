package service

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database"
)

func pauseView(t *testing.T, s *ConfigService) (string, bool) {
	t.Helper()
	v, err := s.ReadClientForSave(1)
	requireNodeTestSuccess(t, err)
	b, err := json.Marshal(v)
	requireNodeTestSuccess(t, err)
	var data struct {
		Version string `json:"pauseVersion"`
		Quota   bool   `json:"quotaPaused"`
	}
	requireNodeTestSuccess(t, json.Unmarshal(b, &data))
	return data.Version, data.Quota
}

func TestExplicitPauseSurvivesIdenticalClientSnapshots(t *testing.T) {
	s, _ := importedClientFixture(t)
	patch := func(fields string) string {
		t.Helper()
		_, err := s.ClientService.editBulk(database.GetDB(), json.RawMessage(`[{"id":1,`+fields+`}]`), "example.test")
		requireNodeTestSuccess(t, err)
		version, _ := pauseView(t, s)
		return version
	}
	const off = `"enable":false`
	first := patch(off)
	if first == "" || patch(`"remark":"metadata"`) != first {
		t.Fatal("missing or unstable pause version")
	}
	second := patch(off)
	if first == second || patch(`"enable":true`) != "" || patch(off) == second {
		t.Fatal("a later disable must fence the earlier decision")
	}
}

func TestEditorDistinguishesManualAndAutomaticPause(t *testing.T) {
	s, _ := pausedEditor(t)
	before, quota := pauseView(t, s)
	if before == "" || !quota {
		t.Fatal("quota pause missing")
	}
	data, base := editorCard(t, s)
	data["remark"] = "metadata"
	requireNodeTestSuccess(t, submitCard(t, s, data, base))
	if v, q := pauseView(t, s); v != before || !q {
		t.Fatal("remark changed pause")
	}
	for range 2 {
		data, base = editorCard(t, s)
		data["enableExplicit"] = true
		requireNodeTestSuccess(t, submitCard(t, s, data, base))
		v, q := pauseView(t, s)
		if v == before || q {
			t.Fatal("lost explicit disable")
		}
		before = v
	}
}
