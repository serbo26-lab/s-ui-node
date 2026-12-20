package nodeagent

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/sagernet/sing-box/adapter"
)

func TestTrafficCutsUseTransferTimesAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	r := NewCoreRuntimeWithState(dir)
	m := NewManagerV2(7, FileStoreV2{Directory: dir}, r)
	requireNodeTestSuccess(t, m.Restore())
	spec, grant := vlessState(m.Status().Epoch, freeV2Port(t))
	const key = "1:100"
	grant.Clients[0].TrafficID = key
	requireNodeTestSuccess(t, m.ApplyAccess(grant))
	requireNodeTestSuccess(t, m.ApplyStructure(spec))
	conn, peer := net.Pipe()
	defer peer.Close()
	tracked := r.core.GetInstance().SessionTracker().RoutedConnection(t.Context(), conn, adapter.InboundContext{Inbound: "vpn", User: "client/1"}, nil, nil)
	defer tracked.Close()
	requireNodeTestSuccess(t, tracked.SetDeadline(time.Now().Add(5*time.Second)))
	send := func(size int) {
		t.Helper()
		go func() { _, _ = peer.Write(make([]byte, size)) }()
		_, err := io.ReadFull(tracked, make([]byte, size))
		requireNodeTestSuccess(t, err)
	}
	send(20)
	cutoff := time.Now().UnixNano()
	send(5)
	// No intermediate poll or tracker drain on this live TCP connection.
	sample := r.Traffic()
	if sample == nil || !sample.PeriodCuts || sample.Users[key].Up != 25 {
		t.Fatal("cumulative bytes not published")
	}
	requireNodeTestSuccess(t, m.Close())
	restarted := NewCoreRuntimeWithState(dir)
	defer restarted.Close()
	request := TrafficCutRequest{Process: sample.Process, Starts: map[string]int64{key: cutoff}}
	body, err := json.Marshal(request)
	requireNodeTestSuccess(t, err)
	handler := HandlerV2(NewManagerV2(7, FileStoreV2{Directory: dir}, restarted))
	for range 2 {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/v2/traffic-cuts", bytes.NewReader(body)))
		var result TrafficCuts
		requireNodeTestSuccess(t, json.Unmarshal(res.Body.Bytes(), &result))
		if res.Code != http.StatusOK || result.Process != sample.Process || result.Users[key] != (TrafficCut{StartNS: cutoff, Up: 20}) {
			t.Fatal("delayed report lost its original period", res.Code, result)
		}
	}
	request.Process = "stale"
	if _, ok := restarted.TrafficCuts(request); ok {
		t.Fatal("wrong ledger accepted")
	}
}

func TestOldTrafficLedgerAndPartialHistory(t *testing.T) {
	dir := t.TempDir()
	const key = "1:100"
	r := NewCoreRuntimeWithState(dir)
	r.traffic.Users = map[string]UserTraffic{key: {Up: 20, Down: 4, At: 100}}
	r.trafficDirty = true
	sample := r.Traffic()
	requireNodeTestSuccess(t, r.Close())
	r = NewCoreRuntimeWithState(dir)
	r.accumulateTraffic([]model.Stats{{Resource: "user", LedgerID: key, Direction: true, DateTime: 102, Traffic: 5, UsageHistory: &model.UsageHistory{{First: 102e9, Last: 102e9, Up: 5}}}})
	requireNodeTestSuccess(t, r.persistTraffic())
	query := TrafficCutRequest{Process: sample.Process, Starts: map[string]int64{key: 101e9}}
	result, ok := r.TrafficCuts(query)
	if !ok || result.Users[key] != (TrafficCut{StartNS: 101e9, Up: 20, Down: 4, Uncertain: true}) {
		t.Fatal("old prefix not isolated", result)
	}
	requireNodeTestSuccess(t, r.Close())
	path := filepath.Join(dir, "traffic.json")
	body, err := os.ReadFile(path)
	requireNodeTestSuccess(t, err)
	var data trafficEnvelope
	requireNodeTestSuccess(t, json.Unmarshal(body, &data))
	// The v1 reader ignores new fields and validates the original sample digest.
	if data.Version != 1 || digestV2(data.Sample) != data.Digest || data.Sample.PeriodCuts {
		t.Fatal("rollback ledger changed")
	}
	data.History[key][0]++
	body, err = json.Marshal(data)
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, os.WriteFile(path, body, 0600))
	broken := NewCoreRuntimeWithState(dir)
	defer broken.Close()
	if broken.Traffic() != nil {
		t.Fatal("accepted corrupt time history")
	}
}

func TestClosedUsageConservesBytesAtWindowEdge(t *testing.T) {
	h := model.UsageHistory{{First: 1, Last: 2, Up: 10, Down: 4}, {First: 3, Last: 5, Up: 6}, {First: 6, Last: 6, Up: 4}}
	total := UserTraffic{Up: 20, Down: 4}
	for _, want := range []TrafficCut{
		{StartNS: 1},
		{StartNS: 3, Up: 10, Down: 4},
		{StartNS: 5, Up: 16, Down: 4, Uncertain: true},
		{StartNS: 6, Up: 16, Down: 4},
		{StartNS: 7, Up: 20, Down: 4},
	} {
		if got := closedUsage(total, h, want.StartNS); got != want {
			t.Errorf("unexpected cutoff %+v, want %+v", got, want)
		}
	}
}

func TestTrafficReceiptPreservesUncommittedIntervals(t *testing.T) {
	dir := t.TempDir()
	r := NewCoreRuntimeWithState(dir)
	const key = "1:100"
	transfer := func(stamp, up int64) {
		r.accumulateTraffic([]model.Stats{{Resource: "user", LedgerID: key, Direction: true, DateTime: stamp, Traffic: up, UsageHistory: &model.UsageHistory{{First: stamp * 1e9, Last: stamp * 1e9, Up: up}}}})
	}
	transfer(101, 2)
	transfer(102, 3)
	first := r.Traffic()
	if first == nil || len(first.Receipt) != 64 {
		t.Fatal("missing receipt")
	}
	first.Users[key] = UserTraffic{}
	transfer(103, 7)
	transfer(104, 11)
	r.acknowledgeUsage("stale")
	if len(r.usageHistory[key]) != 4 {
		t.Fatal("stale acknowledgement discarded traffic")
	}
	second := r.trafficSnapshot(first.Receipt)
	if second == nil || first.Receipt == second.Receipt || len(r.usageHistory[key]) != 3 {
		t.Fatal("wrong prefix after receipt")
	}
	requireNodeTestSuccess(t, r.Close())
	r = NewCoreRuntimeWithState(dir)
	defer r.Close()
	q := TrafficCutRequest{Process: second.Process, Starts: map[string]int64{key: 104e9}}
	got, ok := r.TrafficCuts(q)
	if !ok || got.Users[key] != (TrafficCut{StartNS: 104e9, Up: 12}) {
		t.Fatal("unacknowledged transfer time lost", got)
	}
	mixed := model.UsageHistory{{First: 1, Last: 1, Up: 2}, {First: 2, Last: 2, Down: 4}, {First: 3, Last: 4, Down: 7}, {First: 5, Last: 5, Up: 1}}
	kept := collapseAcknowledged(mixed, 1, 1)
	if len(kept) != 3 || kept[1] != mixed[2] || kept[2] != mixed[3] {
		t.Fatal("partial window lost after acknowledgement")
	}
}

func TestUsageHistoryEncodingRejectsInvalidRows(t *testing.T) {
	h := model.UsageHistory{{First: 12, Last: 13, Up: 3}, {First: 10, Last: 11, Down: 2}}
	b := encodeUsageHistory(h)
	total := UserTraffic{Up: 3, Down: 2}
	got, err := decodeUsageHistory(b, total)
	if err != nil || len(got) != 2 || got[0] != h[0] || got[1] != h[1] {
		t.Fatal("clock adjustment failed round trip")
	}
	for _, bad := range [][]byte{b[:len(b)-1], append(b, b...), encodeUsageHistory(model.UsageHistory{{First: 10, Last: 9, Up: 1}}), bytes.Repeat([]byte{2, 0, 0, 0}, model.MaxUsageWindows+1)} {
		if _, err := decodeUsageHistory(bad, total); err == nil {
			t.Fatal("bad usage history accepted")
		}
	}
}
