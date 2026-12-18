package nodeagent

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database/model"
	"github.com/sagernet/sing-box/adapter"
)

func TestTrafficLedgerSurvivesAgentRestartAndDoesNotExposeMutableMaps(t *testing.T) {
	directory := t.TempDir()
	r := NewCoreRuntimeWithState(directory)
	r.traffic.Users = map[string]UserTraffic{"1:100": {Up: 10, Down: 20, At: 100}}
	r.trafficDirty = true
	sample := r.Traffic()
	if sample == nil {
		t.Fatal("could not persist sample")
	}
	sample.Users["1:100"] = UserTraffic{Up: 9999}
	r.Close()
	restarted := NewCoreRuntimeWithState(directory)
	defer restarted.Close()
	stored := restarted.Traffic()
	if stored == nil || stored.Process != sample.Process || stored.Users["1:100"].Up != 10 {
		t.Fatal("restart reset or corrupted usage", stored)
	}
	info, err := os.Stat(filepath.Join(directory, "traffic.json"))
	if err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("traffic ledger is not private", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "traffic.json"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	broken := NewCoreRuntimeWithState(directory)
	defer broken.Close()
	if broken.Traffic() != nil || broken.Validate([]byte(`{}`)) == nil {
		t.Fatal("corrupted ledger silently reset accounting")
	}
}

func TestProxyAndNamedTrafficMapToSameStableClientAcrossAccessChanges(t *testing.T) {
	a := AccessSnapshot{Clients: []Grant{{Name: "client/1/g1/n1", TrafficID: "1:100", Credentials: map[string]json.RawMessage{"http": json.RawMessage(`{"username":"example-user","password":"fixture"}`)}}}}
	for _, gen := range []int{1, 2} {
		name := fmt.Sprintf("client/1/g%d/n%d", gen, gen)
		a.Clients[0].Name = name
		config := []byte(fmt.Sprintf(`{"inbounds":[{"type":"http","tag":"proxy","users":[{"username":"example-user"}]},{"type":"vless","tag":"vpn","users":[{"name":%q}]}]}`, name))
		owners := trafficOwners(config, &a)
		for _, login := range []core.TrafficLogin{{Inbound: "proxy", Login: "example-user"}, {Inbound: "vpn", Login: name}} {
			if owners[login].LedgerID != "1:100" {
				t.Fatal("proxy and UUID users do not share quota identity", owners)
			}
		}
	}
}

func TestAgentTrafficKeepsLedgerOnCollidingAndReusedLogins(t *testing.T) {
	const login = "client/1/g1/n1"
	a := AccessSnapshot{NodeID: 1, Epoch: "fixture", Revision: 1, Clients: []Grant{
		{Name: login, TrafficID: "1:100", All: true, Credentials: map[string]json.RawMessage{"http": json.RawMessage(`{"username":"fixture","password":"test"}`)}},
		{Name: "client/2/g1/n1", TrafficID: "2:100", All: true, Credentials: map[string]json.RawMessage{"http": json.RawMessage(`{"username":"client/1/g1/n1","password":"demo"}`)}},
	}}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	config := []byte(`{"inbounds":[{"type":"http","tag":"proxy","users":[{"username":"client/1/g1/n1"}]},{"type":"vless","tag":"vpn","users":[{"name":"client/1/g1/n1"}]}]}`)
	tracker := core.NewSessionTracker()
	tracker.SetTrafficOwners(trafficOwners(config, &a))
	flow := func(tag string) func() {
		left, right := net.Pipe()
		conn := tracker.RoutedConnection(t.Context(), left, adapter.InboundContext{Inbound: tag, User: login}, nil, nil)
		t.Cleanup(func() { conn.Close(); right.Close() })
		return func() {
			go func() { _, _ = right.Write([]byte("payload")) }()
			if _, err := io.ReadFull(conn, make([]byte, 7)); err != nil {
				t.Fatal(err)
			}
		}
	}
	r := &CoreRuntime{}
	proxy := flow("proxy")
	proxy()
	flow("vpn")()
	flow("unknown")()
	a.Clients[1].TrafficID = "3:200"
	next := trafficOwners(config, &a)
	tracker.StageTrafficOwners(next)
	before := len(tracker.Sessions())
	flow("proxy")
	if len(tracker.Sessions()) != before {
		t.Fatal("pending agent login created a persistent unmetered session")
	}
	flow("vpn")()
	tracker.SetTrafficOwners(next)
	proxy()
	flow("proxy")()
	r.accumulateTraffic(*tracker.GetStats())
	if r.traffic.Users["1:100"].Up != 14 || r.traffic.Users["2:100"].Up != 14 || r.traffic.Users["3:200"].Up != 7 || len(r.traffic.Users) != 3 || r.traffic.Up != 42 {
		t.Fatalf("misattributed agent bytes: %+v", r.traffic)
	}
}

func TestAgentTrafficBounds(t *testing.T) {
	r := &CoreRuntime{}
	for _, size := range []int64{math.MaxInt64 - 1, 17, -4} {
		r.accumulateTraffic([]model.Stats{
			{Resource: "inbound", Direction: true, Traffic: size},
			{Resource: "user", Direction: true, Traffic: size, Tag: "owner", LedgerID: "1:100"},
			{Resource: "user", Traffic: 1, Tag: "owner", LedgerID: "1:100"},
		})
	}
	got := r.traffic.Users["1:100"]
	if r.traffic.Up != math.MaxInt64 || got.Up != math.MaxInt64 || got.Down != 3 {
		t.Fatalf("unexpected agent totals: %d / %d / %d", r.traffic.Up, got.Up, got.Down)
	}
}
