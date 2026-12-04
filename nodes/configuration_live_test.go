package nodes

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

func TestLiveConfigurationReadAuthenticatesWithoutReconciliation(t *testing.T) {
	f := liveSetup(t, 1)
	node := f.nodes[0]
	want := nodeagent.ConfigurationSnapshot{NodeID: uint64(node.Id), Epoch: node.ControlEpoch, SpecRevision: 7, SpecDigest: "spec", AccessRevision: 4, AccessDigest: "access", AppliedAccessRevision: 4, AppliedAccessDigest: "access", Running: true, CapturedAt: 100, Config: json.RawMessage(`{"inbounds":[],"route":{"final":"direct"}}`)}
	server, identity := controlHandlerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/configuration" || r.Method != http.MethodGet || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(want)
	}))
	node.Address, node.ControlCA, node.ControlCertificate, node.ControlKey = server.URL, identity.CA, identity.Certificate, identity.Key
	requireNodeTestSuccess(t, f.db.Save(&node).Error)
	var before model.Node
	requireNodeTestSuccess(t, f.db.First(&before, node.Id).Error)
	var count int64
	requireNodeTestSuccess(t, f.db.Model(&model.NodeTask{}).Count(&count).Error)
	got, err := ReadLiveConfiguration(context.Background(), node.Id)
	requireNodeTestSuccess(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("runtime configuration was replaced by a panel projection", got)
	}
	var after model.Node
	requireNodeTestSuccess(t, f.db.First(&after, node.Id).Error)
	var afterCount int64
	requireNodeTestSuccess(t, f.db.Model(&model.NodeTask{}).Count(&afterCount).Error)
	if !reflect.DeepEqual(before, after) || afterCount != count || f.managers[0].Status().SpecRevision != 0 {
		t.Fatal("a live observation changed node health, tasks or runtime")
	}
}

func TestLiveConfigurationRejectsResponseFromReplacedManagementTarget(t *testing.T) {
	f := liveSetup(t, 1)
	node := f.nodes[0]
	server, identity := controlHandlerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := f.db.Model(&model.Node{}).Where("id = ?", node.Id).UpdateColumn("management_generation", gorm.Expr("management_generation + 1")).Error; err != nil {
			http.Error(w, "update failed", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(nodeagent.ConfigurationSnapshot{NodeID: uint64(node.Id), Epoch: node.ControlEpoch, Running: true, Config: json.RawMessage(`{"inbounds":[]}`)})
	}))
	node.Address, node.ControlCA, node.ControlCertificate, node.ControlKey = server.URL, identity.CA, identity.Certificate, identity.Key
	requireNodeTestSuccess(t, f.db.Save(&node).Error)
	value, err := ReadLiveConfiguration(context.Background(), node.Id)
	if err == nil || err.Error() != "management_target_changed" || len(value.Config) != 0 {
		t.Fatal("an in-flight response from an old management target was exposed", err)
	}
}

func TestLiveConfigurationRejectsWrongIdentityAndOldAgent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		id     uint64
		epoch  string
		want   string
	}{
		{"wrong node", http.StatusOK, 2, "current", "v2_identity_mismatch"},
		{"wrong epoch", http.StatusOK, 1, "previous", "v2_identity_mismatch"},
		{"old agent", http.StatusNotFound, 1, "current", "node_runtime_configuration_upgrade_required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := liveSetup(t, 1)
			node := f.nodes[0]
			node.ControlEpoch = "current"
			server, identity := controlHandlerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(nodeagent.ConfigurationSnapshot{NodeID: tc.id, Epoch: tc.epoch, Config: json.RawMessage(`{"inbounds":[]}`)})
			}))
			node.Address, node.ControlCA, node.ControlCertificate, node.ControlKey = server.URL, identity.CA, identity.Certificate, identity.Key
			requireNodeTestSuccess(t, f.db.Save(&node).Error)
			if _, err := ReadLiveConfiguration(context.Background(), node.Id); err == nil || err.Error() != tc.want {
				t.Fatal("unexpected runtime read result", err)
			}
		})
	}
}
