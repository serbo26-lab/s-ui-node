package sub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"gorm.io/gorm"
)

type srGroupMode struct {
	group      string
	restricted bool
}

type srGroupModeChange struct {
	name            string
	manual, offline bool
	before, after   srGroupMode
}

// The first node can be both assigned manually and inherited. The second
// remains available, so stale partial lists cannot pass as valid responses.
func TestShadowrocketEffectiveGroupModeDuringGET(t *testing.T) {
	ordinary, restricted := srGroupMode{"pilot", false}, srGroupMode{"pilot", true}
	other := srGroupMode{"other", false}
	for _, tc := range []srGroupModeChange{
		{"restrict-inherited", false, false, ordinary, restricted},
		{"restrict-overlap", true, false, ordinary, restricted},
		{"release-overlap", true, false, restricted, ordinary},
		{"add-group-to-manual", true, false, other, restricted},
		{"replace-group-retain-manual", true, false, restricted, other},
		{"different-group", true, false, other, srGroupMode{"other", true}},
		{"unavailable-node", false, true, ordinary, restricted},
	} {
		t.Run(tc.name, tc.check)
	}
}

func (tc srGroupModeChange) hosts(m srGroupMode, group string) []string {
	if tc.offline || (m.group == group && m.restricted) {
		return []string{"node2.invalid"}
	}
	return []string{"node1.invalid", "node2.invalid"}
}

func (tc srGroupModeChange) check(t *testing.T) {
	c, handler := srIntegratedGroup(t, true)
	db := database.GetDB()
	srTestOK(t, db.Model(&model.NodeGroup{}).Where("node_id = ?", 1).
		Updates(map[string]any{"group": tc.before.group, "warp_only": tc.before.restricted}).Error)
	if tc.manual {
		c.DirectNodes = json.RawMessage("[1,2]")
		srTestOK(t, nodes.SaveClientAssignments(db, &c))
	}
	if tc.offline {
		srTestOK(t, db.Model(&model.Node{}).Where("id = ?", 1).Update("agent_running", false).Error)
	}
	start := ShadowrocketPreview(c.Id)
	before, want := tc.hosts(tc.before, c.Group), tc.hosts(tc.after, c.Group)
	srExpectList(t, handler, start.Servers, 200, before...)
	res := srGroupEditDuringGET(t, handler, start.Servers, tc.after)
	srCheckGroupEditResponse(t, res, before, want)
	var current model.Client
	srTestOK(t, db.First(&current, c.Id).Error)
	if current.NodeAssignmentRevision != c.NodeAssignmentRevision || current.NodeGeneration != c.NodeGeneration {
		t.Fatal("expected a publication-only change")
	}
	srExpectList(t, handler, start.Servers, 200, want...)
	end := ShadowrocketPreview(c.Id)
	if end.Count != len(want) || end.Servers != start.Servers || end.Rules != start.Rules {
		t.Fatal("preview no longer matches current publication")
	}
}

func srGroupEditDuringGET(t *testing.T, handler http.Handler, url string, after srGroupMode) *httptest.ResponseRecorder {
	t.Helper()
	db := database.GetDB()
	changed := false
	srTestOK(t, db.Callback().Query().After("gorm:query").Register("sr_test_effective_mode", func(tx *gorm.DB) {
		if changed || tx.Statement.Table != "warp_assignments" {
			return
		}
		changed = true
		edit := nodes.NodeGroupsRequest{NodeID: 1, Groups: []string{after.group}, WarpOnlyGroups: []string{}}
		if after.restricted {
			edit.WarpOnlyGroups = edit.Groups
		}
		srTestOK(t, nodes.SaveNodeGroups(edit, "fixture"))
	}))
	res := srRequest(handler, http.MethodGet, url)
	if !changed {
		t.Fatal("group edit did not run")
	}
	return res
}

func srCheckGroupEditResponse(t *testing.T, res *httptest.ResponseRecorder, before, want []string) {
	t.Helper()
	if len(before) != len(want) {
		if res.Code != http.StatusBadRequest || res.Body.String() != "Error!" || res.Header().Get("Profile-Title") != "" {
			t.Fatalf("stale policy was not rejected cleanly (HTTP %d)", res.Code)
		}
	} else {
		if res.Code != http.StatusOK {
			t.Fatalf("unrelated change interrupted publication (HTTP %d)", res.Code)
		}
		srCheckHosts(t, res.Body.Bytes(), want)
	}
}
