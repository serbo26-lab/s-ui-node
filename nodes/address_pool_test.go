package nodes

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes/addresses"
)

func addressFixture(t *testing.T) (liveFixture, *cloudFixture, model.NodeDomainBinding) {
	t.Helper()
	f := liveSetup(t, 1)
	cloud := newCloudFixture(t)
	profile := profileFixture(t, "token")
	node := &f.nodes[0]
	node.AgentAddressPoolVersion = 1
	requireNodeTestSuccess(t, f.db.Save(node).Error)
	requireNodeTestSuccess(t, f.db.Save(&model.NodeInstallation{NodeId: node.Id, IP: "192.0.2.1", Ready: true}).Error)
	domain := model.NodeDomainBinding{NodeId: node.Id, Mode: "managed", FQDN: "pool.example.com", AppliedFQDN: "pool.example.com", ProfileId: profile.Id, ZoneId: fixtureZone, Generation: 1, State: "ready", ExpectedIP: "192.0.2.1"}
	requireNodeTestSuccess(t, f.db.Save(&domain).Error)
	_, err := ensureResourceRecord(context.Background(), node.Id, profile, fixtureZone, domain.FQDN, "A", domain.ExpectedIP)
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, SaveNodeAddresses(AddressPoolRequest{NodeID: node.Id, Members: []addresses.Member{{IP: "192.0.2.1", Rotate: true}, {IP: "192.0.2.2", Rotate: true}}, Method: addresses.Sequential, IntervalSeconds: 60}, "test"))
	return f, cloud, domain
}

func addressPool(t *testing.T, f liveFixture) model.NodeAddressPool {
	t.Helper()
	var pool model.NodeAddressPool
	requireNodeTestSuccess(t, f.db.First(&pool, whereNodeID, f.nodes[0].Id).Error)
	return pool
}

func TestAddressSwitchLostAcknowledgementAndRestore(t *testing.T) {
	f, cloud, domain := addressFixture(t)
	node := f.nodes[0]
	before := addressPool(t, f)
	var record model.NodeDNSRecord
	requireNodeTestSuccess(t, f.db.Where(whereNodeID, node.Id).First(&record).Error)
	request := AddressSwitchRequest{NodeID: node.Id, ExpectedVersion: before.Version, IP: "192.0.2.2", RequestKey: "00000000-0000-4000-8000-000000000001"}
	requireNodeTestSuccess(t, SwitchNodeAddress(request, "test"))
	requireNodeTestSuccess(t, SwitchNodeAddress(request, "test"))
	cloud.failPatchAck = true
	if _, err := reconcileAddressPool(context.Background(), node, &domain); err == nil {
		t.Fatal("lost acknowledgement accepted")
	}
	pending := addressPool(t, f)
	if pending.PublishedIP != before.PublishedIP || pending.PendingId == 0 {
		t.Fatal("unconfirmed address published")
	}
	requireAddressReconcile(t, f, &domain)
	after := addressPool(t, f)
	if after.PublishedIP != request.IP || after.PendingId != 0 || after.LastError != "" || cloud.Writes() != 2 {
		t.Fatal("retry duplicated write or lost durable intent", after)
	}
	if domain.Generation != 1 || node.ControlEpoch != f.managers[0].Status().Epoch {
		t.Fatal("DNS rotation changed domain or control identity")
	}
	// Restore the earlier native database checkpoint while the provider retains
	// its newer owned record. Reconciliation adopts it without a rollback write.
	requireNodeTestSuccess(t, f.db.Save(&before).Error)
	domain.ExpectedIP = before.PublishedIP
	requireNodeTestSuccess(t, f.db.Save(&domain).Error)
	requireNodeTestSuccess(t, f.db.Save(&record).Error)
	requireAddressReconcile(t, f, &domain)
	if addressPool(t, f).PublishedIP != request.IP || cloud.Writes() != 2 {
		t.Fatal("restored checkpoint rolled back DNS")
	}
}

func requireAddressReconcile(t *testing.T, f liveFixture, domain *model.NodeDomainBinding) {
	t.Helper()
	handled, err := reconcileAddressPool(context.Background(), f.nodes[0], domain)
	requireNodeTestSuccess(t, err)
	if !handled {
		t.Fatal("configured pool bypassed")
	}
}

func TestAddressAutomaticCycleExclusionAndNoCatchUp(t *testing.T) {
	f, cloud, domain := addressFixture(t)
	pool := addressPool(t, f)
	requireNodeTestSuccess(t, f.db.Model(&pool).Updates(map[string]interface{}{"automatic": true, "next_switch_at": time.Now().Add(-time.Hour).Unix()}).Error)
	requireAddressReconcile(t, f, &domain)
	pool = addressPool(t, f)
	if pool.PublishedIP != "192.0.2.2" || pool.NextSwitchAt <= time.Now().Unix() {
		t.Fatal("automatic switch did not schedule from acknowledgement")
	}
	requireAddressReconcile(t, f, &domain)
	if cloud.Writes() != 2 {
		t.Fatal("replayed missed rotations")
	}
	requireNodeTestSuccess(t, f.db.Model(&model.NodeAddress{}).Where("node_id = ? AND ip = ?", pool.NodeId, "192.0.2.1").Update("rotate", false).Error)
	requireNodeTestSuccess(t, f.db.Model(&pool).Update("next_switch_at", time.Now().Unix()-1).Error)
	requireAddressReconcile(t, f, &domain)
	if cloud.Writes() != 2 {
		t.Fatal("excluded or sole current member selected")
	}
}

func TestAddressForeignDNSIsNotOverwritten(t *testing.T) {
	f, cloud, domain := addressFixture(t)
	var record model.NodeDNSRecord
	requireNodeTestSuccess(t, f.db.First(&record, whereNodeID, domain.NodeId).Error)
	cloud.Put(resourceRecord{Id: record.RemoteId, Name: record.Name, Type: "A", Content: "192.0.2.99", Comment: record.Owner})
	if _, err := reconcileAddressPool(context.Background(), f.nodes[0], &domain); err == nil {
		t.Fatal("unapproved provider address accepted")
	}
	if cloud.Writes() != 1 || addressPool(t, f).PublishedIP != "192.0.2.1" || domain.State != "ready" {
		t.Fatal("drift overwrote DNS or disabled working domain")
	}
}

func TestPauseAddressRotationDoesNotWriteAnUnappliedTarget(t *testing.T) {
	f, cloud, domain := addressFixture(t)
	pool := addressPool(t, f)
	requireNodeTestSuccess(t, SwitchNodeAddress(AddressSwitchRequest{NodeID: pool.NodeId, ExpectedVersion: pool.Version, RequestKey: "00000000-0000-4000-8000-000000000003", IP: "192.0.2.2"}, "test"))
	pool = addressPool(t, f)
	requireNodeTestSuccess(t, SaveNodeAddresses(AddressPoolRequest{Action: "pause", NodeID: pool.NodeId, ExpectedVersion: pool.Version}, "test"))
	requireAddressReconcile(t, f, &domain)
	after := addressPool(t, f)
	if cloud.Writes() != 1 || after.PendingId != 0 || after.PublishedIP != "192.0.2.1" || after.Automatic {
		t.Fatal("pause applied a cancelled target", after)
	}
}

func TestAddressPoolAliasesRejectRealityLoopButAllowSeparateTLS(t *testing.T) {
	f, _, _ := addressFixture(t)
	options := json.RawMessage(`{"listen":"::","listen_port":443,"tls":{"enabled":true,"reality":{"enabled":true,"handshake":{"server":"192.0.2.2","server_port":443}}}}`)
	requireNodeTestSuccess(t, f.db.Create(&model.NodeInbound{NodeId: f.nodes[0].Id, Tag: "pool-reality", ConnectionKey: "pool-reality", Type: "vless", Enable: true, Options: options}).Error)
	members, err := loadAddressMembers(f.db, f.nodes[0].Id)
	requireNodeTestSuccess(t, err)
	if err := validateAddressListeners(f.db, f.nodes[0].Id, members); err != errRealityHandshakeLoop {
		t.Fatal("secondary local IP did not participate in loop protection", err)
	}
	options = json.RawMessage(`{"listen":"::","listen_port":443,"tls":{"enabled":true,"reality":{"enabled":true,"handshake":{"server":"192.0.2.2","server_port":8443}}}}`)
	requireNodeTestSuccess(t, f.db.Model(&model.NodeInbound{}).Where(whereNodeID, f.nodes[0].Id).Update("options", options).Error)
	requireNodeTestSuccess(t, validateAddressListeners(f.db, f.nodes[0].Id, members))
}

func TestAddressRotationKeepsCertificateRequestAndAcceptsOnlyPoolDNS(t *testing.T) {
	f, _, domain := addressFixture(t)
	request := nodeagent.CertificateRequest{Method: "http01", ExpectedIP: domain.ExpectedIP}
	requireNodeTestSuccess(t, addressCertificateRequest(f.nodes[0], domain, &request))
	first, _ := json.Marshal(request)
	pool := addressPool(t, f)
	requireNodeTestSuccess(t, SwitchNodeAddress(AddressSwitchRequest{NodeID: pool.NodeId, ExpectedVersion: pool.Version, RequestKey: "00000000-0000-4000-8000-000000000002", IP: "192.0.2.2"}, "test"))
	requireAddressReconcile(t, f, &domain)
	request = nodeagent.CertificateRequest{Method: "http01", ExpectedIP: domain.ExpectedIP}
	requireNodeTestSuccess(t, addressCertificateRequest(f.nodes[0], domain, &request))
	second, _ := json.Marshal(request)
	if string(first) != string(second) {
		t.Fatal("DNS-only rotation changed certificate request")
	}
	old := resourceLookupIP
	t.Cleanup(func() { resourceLookupIP = old })
	resourceLookupIP = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.1")}}, nil
	}
	requireNodeTestSuccess(t, verifyNodeDomainAddress(context.Background(), f.nodes[0], domain))
	resourceLookupIP = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.99")}}, nil
	}
	if err := verifyNodeDomainAddress(context.Background(), f.nodes[0], domain); err == nil {
		t.Fatal("foreign resolver answer accepted")
	}
}
