package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/alireza0/s-ui/antiabuse/wire"
	"github.com/alireza0/s-ui/database/model"
)

func assignTestNodes(t *testing.T, c *Controller, nodes ...uint) {
	t.Helper()
	for _, id := range nodes {
		for _, row := range []any{
			&model.Node{Id: id, Enable: true, ControlEpoch: "test"},
			&model.NodeAccessState{NodeId: id, DesiredRevision: 1, AppliedRevision: 1},
			&model.ClientNode{ClientId: 1, NodeId: id, Active: true},
		} {
			if err := c.store.db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	c.tick(context.Background())
}

func reportNode(c *Controller, source string, sequence uint64, addresses ...string) *wire.Decision {
	result := observationResult{work: c.view.Load(), source: source, requested: c.now(), answer: make(chan *wire.Decision, 1)}
	if sequence == 0 {
		result.err = errors.New("offline")
	} else {
		result.header = wire.Header{Boot: "test", Sequence: sequence, Complete: true}
		var zero int64
		for _, ip := range addresses {
			result.entries = append(result.entries, wire.Observation{Client: "1:100", Address: netip.MustParseAddr(ip), ActivityAgeMillis: &zero})
		}
	}
	c.respond(context.Background(), result)
	return <-result.answer
}

func TestOfflineNodeDoesNotSuspendLocalAdmission(t *testing.T) {
	c, r, now := localController(t)
	assignTestNodes(t, c, 7)
	first := nativeFlow(t, r, "192.0.2.1")
	first.Activity(1)
	reportNode(c, "node:7", 0)
	row := c.Status([]uint{1}).Clients[0]
	if !row.Available || !row.Partial || !row.Applied || activeCountOrMissing(row.ActiveCount) != 1 {
		t.Fatalf("unreachable node hid active local address: %+v", row)
	}
	*now = now.Add(time.Second)
	second := nativeFlow(t, r, "192.0.2.2")
	for i := 0; i <= 24; i++ {
		first.Activity(1)
		second.Activity(1)
		reportNode(c, "node:7", 0)
		if i < 24 {
			*now = now.Add(5 * time.Second)
		}
	}
	row = c.Status([]uint{1}).Clients[0]
	if row.Checking || row.Denied != 1 || !row.Applied || row.LastExceededAt == nil || second.Permit() || !first.Permit() {
		t.Fatalf("failed to enforce local limit during outage: %+v", row)
	}
}

func remotePair(t *testing.T) (*Controller, *time.Time) {
	t.Helper()
	c, _, now := localController(t)
	if err := c.store.db.Model(&model.Client{}).Where("id = ?", 1).Update("inbounds", json.RawMessage(`[]`)).Error; err != nil {
		t.Fatal(err)
	}
	assignTestNodes(t, c, 7, 8)
	return c, now
}

func acknowledgeNode(t *testing.T, c *Controller, source string, d *wire.Decision) {
	t.Helper()
	if d == nil || len(d.Rules) != 1 || !d.Rules[0].Complete {
		t.Fatal("no usable decision", d)
	}
	c.appliedResult(applicationResult{work: c.view.Load(), source: source, signature: ruleSignature(d.Rules)})
}

func TestRemoteOnlyOutageAndRejoin(t *testing.T) {
	c, _ := remotePair(t)
	status := func() ClientStatus { return c.Status([]uint{1}).Clients[0] }
	if row := status(); row.Available || row.ActiveCount != nil || row.Applied {
		t.Fatal("no remote data", row)
	}
	const a, b = "192.0.2.1", "192.0.2.2"
	acknowledgeNode(t, c, "node:7", reportNode(c, "node:7", 1, a))
	if row := status(); !row.Available || !row.Partial || !row.Applied || activeCountOrMissing(row.ActiveCount) != 1 {
		t.Fatal("single reporting node", row)
	}
	acknowledgeNode(t, c, "node:8", reportNode(c, "node:8", 1, a, b))
	if row := status(); row.Partial || activeCountOrMissing(row.ActiveCount) != 2 || !row.Checking {
		t.Fatal("merge and deduplicate", row)
	}
	reportNode(c, "node:8", 0)
	acknowledgeNode(t, c, "node:7", reportNode(c, "node:7", 2, a))
	if row := status(); !row.Partial || !row.Applied || row.Checking || activeCountOrMissing(row.ActiveCount) != 1 {
		t.Fatal("lost node retained its address", row)
	}
	d := reportNode(c, "node:8", 2, a, b)
	acknowledgeNode(t, c, "node:7", reportNode(c, "node:7", 3, a))
	if row := status(); row.Applied {
		t.Fatal("old acknowledgement reused", row)
	}
	acknowledgeNode(t, c, "node:8", d)
	if row := status(); !row.Applied || row.Partial || activeCountOrMissing(row.ActiveCount) != 2 {
		t.Fatal("rejoin", row)
	}
}

func TestRemoteOnlyZeroAndLossOfLastReport(t *testing.T) {
	c, now := remotePair(t)
	status := func() ClientStatus { return c.Status([]uint{1}).Clients[0] }
	acknowledgeNode(t, c, "node:8", reportNode(c, "node:8", 1, "192.0.2.1"))
	*now = now.Add(15 * time.Second)
	acknowledgeNode(t, c, "node:7", reportNode(c, "node:7", 1))
	if row := status(); !row.Partial || !row.Applied || activeCountOrMissing(row.ActiveCount) != 0 {
		t.Fatal("fresh empty node and stale sibling", row)
	}
	reportNode(c, "node:7", 0)
	if row := status(); row.Partial || row.Available || row.Applied || row.ActiveCount != nil {
		t.Fatal("all remote nodes offline", row)
	}
}

func createRemoteGroup(t *testing.T, c *Controller) ([]uint, []wire.Observation) {
	t.Helper()
	var clients []model.Client
	var bindings []model.ClientNode
	var ids []uint
	var entries []wire.Observation
	var zero int64
	for id := uint(2); id <= 87; id++ {
		ids = append(ids, id)
		clients = append(clients, model.Client{Id: id, CreatedAt: 100, Name: fmt.Sprintf("client-%d", id), Enable: true,
			Group: "group", Inbounds: json.RawMessage("[]"), Config: json.RawMessage("{}")})
		for _, node := range []uint{7, 8} {
			bindings = append(bindings, model.ClientNode{ClientId: id, NodeId: node, Active: true})
		}
		for _, ip := range []string{"192.0.2.10", "192.0.2.11"} {
			entries = append(entries, wire.Observation{Client: fmt.Sprintf("%d:100", id), Address: netip.MustParseAddr(ip), ActivityAgeMillis: &zero})
		}
	}
	for _, rows := range []any{&clients, &bindings} {
		if err := c.store.db.Create(rows).Error; err != nil {
			t.Fatal(err)
		}
	}
	return ids, entries
}

func TestSharedOutageStillEnforcesGroupLimitOnReportingNode(t *testing.T) {
	c, _, now := localController(t)
	assignTestNodes(t, c, 7, 8)
	ids, entries := createRemoteGroup(t, c)
	c.tick(context.Background())
	w := c.view.Load()
	for seq := uint64(1); seq <= 25; seq++ {
		*now = now.Add(5 * time.Second)
		reportNode(c, "node:8", 0)
		result := observationResult{work: w, source: "node:7", requested: *now, answer: make(chan *wire.Decision, 1),
			header: wire.Header{Boot: "test", Sequence: seq, Complete: true}, entries: entries}
		c.respond(context.Background(), result)
		d := <-result.answer
		if d == nil || len(d.Rules) != len(ids)+1 {
			t.Fatal("missing node rules")
		}
		c.appliedResult(applicationResult{work: w, source: result.source, signature: ruleSignature(d.Rules)})
	}
	for _, row := range c.Status(ids).Clients {
		if !row.Partial || !row.Applied || activeCountOrMissing(row.ActiveCount) != 2 || row.LimitSource != "group" || row.Denied != 1 || row.LastExceededAt == nil {
			t.Fatalf("group member lost its count or limit: %+v", row)
		}
	}
}

func TestPendingAccessRevisionDropsOldNodeReport(t *testing.T) {
	c, _, _ := localController(t)
	assignTestNodes(t, c, 7)
	reportNode(c, "node:7", 1, "192.0.2.1")
	if err := c.store.db.Model(&model.NodeAccessState{}).Where("node_id = ?", 7).Update("desired_revision", 2).Error; err != nil {
		t.Fatal(err)
	}
	c.tick(context.Background())
	if row := c.Status([]uint{1}).Clients[0]; !row.Partial || !row.Applied || activeCountOrMissing(row.ActiveCount) != 0 {
		t.Fatal("obsolete access revision still counted", row)
	}
}
