package service

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/alireza0/s-ui/nodes"
)

func TestAssignmentContinuityKeepsEditorConflicts(t *testing.T) {
	db := groupAssignmentDB(t)
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", groupClient("partial", "alpha", []uint{2})))
	svc := &ConfigService{}
	api, err := svc.ReadClientForSave(1)
	requireNodeTestSuccess(t, err)
	form, err := svc.EditorClients("1")
	requireNodeTestSuccess(t, err)
	for index, groups := range [][]string{{"alpha"}, {}} {
		requireNodeTestSuccess(t, nodes.SaveNodeGroups(nodes.NodeGroupsRequest{NodeID: 1, ExpectedRevision: uint64(index), Groups: groups}, "fixture"))
	}
	c := requireClientNodeSources(t, "1", "[2]", "[2]", "[]")
	if c.NodeGeneration != api.Client.NodeGeneration {
		t.Error("unrelated group policy invalidated the surviving grant")
	}
	// The visible assignments match again, but an older writer must refresh.
	_, err = svc.SaveClientIfCurrent(1, api.Revision, "del", nil, "fixture", "localhost")
	if !errors.Is(err, ErrClientRevision) {
		t.Fatalf("stale conditional API request: %v", err)
	}
	_, err = svc.SaveEditorClients("del", json.RawMessage("1"), `{"1":"`+form[0].EditRevision+`"}`, "fixture", "localhost")
	if !errors.Is(err, ErrClientRevision) {
		t.Fatalf("stale editor request: %v", err)
	}
}
