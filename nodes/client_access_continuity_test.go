package nodes

import (
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func TestAssignmentContinuityWhileAgentIsBehind(t *testing.T) {
	f := liveSetup(t, 2)
	assign := func(ids string) {
		t.Helper()
		f.client.DirectNodes = json.RawMessage(ids)
		requireNodeTestSuccess(t, f.db.Transaction(func(tx *gorm.DB) error {
			if err := PrepareClientCredentials(tx, &f.client); err != nil {
				return err
			}
			if err := tx.Save(&f.client).Error; err != nil {
				return err
			}
			return SaveClientAssignments(tx, &f.client)
		}))
	}
	retainedOnly := func() {
		t.Helper()
		links, err := ClientInbounds(f.db, f.client)
		requireNodeTestSuccess(t, err)
		if len(links) != 1 || !strings.Contains(string(links[0].Addrs), "second.example") {
			t.Fatalf("expected only the confirmed second node, got %d links", len(links))
		}
	}
	assign("[1,2]")
	reconcileAll(t.Context())
	// Reconciliation can add credentials for supported proxy protocols.
	requireNodeTestSuccess(t, f.db.First(&f.client, f.client.Id).Error)
	if f.links(t) != 2 {
		t.Fatal("missing initial publication")
	}
	first := effectiveUserName(f.db, f.nodes[0], f.client)
	second := effectiveUserName(f.db, f.nodes[1], f.client)
	assign("[2]")
	retainedOnly()
	// Regrant before either controller poll. The old first grant must
	// stay hidden until the agent has replaced it.
	assign("[1,2]")
	retainedOnly()
	if effectiveUserName(f.db, f.nodes[0], f.client) == first || effectiveUserName(f.db, f.nodes[1], f.client) != second {
		t.Fatal("only the withdrawn grant should change")
	}
	requireNodeTestSuccess(t, ReconcileAccess(t.Context(), 2))
	retainedOnly()
	requireNodeTestSuccess(t, ReconcileAccess(t.Context(), 1))
	if f.links(t) != 2 {
		t.Fatal("regranted node still hidden after confirmation")
	}
	f.client.Expiry = 4102444800
	assign("[2]")
	if f.links(t) != 0 || effectiveUserName(f.db, f.nodes[1], f.client) == second {
		t.Fatal("simultaneous expiry change must invalidate all sessions")
	}
}
