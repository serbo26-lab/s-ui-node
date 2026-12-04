package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func configurationTestRequest(t *testing.T, view NodeConfiguration, config map[string]interface{}) json.RawMessage {
	t.Helper()
	body, err := json.Marshal(config)
	requireNodeTestSuccess(t, err)
	request := SaveConfigurationRequest{NodeID: view.NodeID, ExpectedVersion: &view.SettingsVersion,
		ExpectedTemplateVersion: &view.TemplateTargetVersion, ExpectedGeneration: &view.ManagementGeneration,
		ExpectedDigest: view.AuthoringDigest, InboundIdentities: view.InboundIdentities, Config: body}
	body, err = json.Marshal(request)
	requireNodeTestSuccess(t, err)
	return body
}

func configurationTestRead(t *testing.T) (NodeConfiguration, map[string]interface{}) {
	t.Helper()
	view, err := ReadConfiguration(1)
	requireNodeTestSuccess(t, err)
	config, err := objectJSON(view.Config)
	requireNodeTestSuccess(t, err)
	return view, config
}

func TestConfigurationReadDoesNotAllocateOrDeploy(t *testing.T) {
	f := liveSetup(t, 1)
	counts := func() []int64 {
		result := []int64{}
		for _, row := range []interface{}{&model.NodeInbound{}, &model.NodeGeneratedMaterial{}, &model.NodePortReservation{}, &model.NodeTemplateVersion{}, &model.Changes{}, &model.NodeTask{}} {
			var count int64
			requireNodeTestSuccess(t, f.db.Model(row).Count(&count).Error)
			result = append(result, count)
		}
		return result
	}
	before := counts()
	view, _ := configurationTestRead(t)
	_, _ = configurationTestRead(t)
	after := counts()
	for i := range before {
		if before[i] != after[i] {
			t.Fatal("read allocated or queued state", before, after)
		}
	}
	if len(view.InboundIdentities) != 1 || view.InboundIdentities[0].ConnectionKey != "primary" || len(view.UnresolvedFields) == 0 {
		t.Fatal("missing pending logical identity/resource information", view)
	}
	if view.DesiredSpecRevision != 0 || f.managers[0].Status().SpecRevision != 0 || bytes.Contains(view.Config, []byte(`"users"`)) {
		t.Fatal("read deployed a configuration or exposed access")
	}
}

func TestConfigurationRoundTripPersistsRootAndDetachesEditedPublicSources(t *testing.T) {
	f := liveSetup(t, 1)
	f.run(t, 0)
	before, config := configurationTestRead(t)
	identity := before.InboundIdentities[0]
	inbound := config["inbounds"].([]interface{})[0].(map[string]interface{})
	inbound["listen_port"] = json.Number("25443")
	inbound["tcp_fast_open"] = true
	inbound["tls"].(map[string]interface{})["server_name"] = "node.example.com"
	config["dns"] = map[string]interface{}{"servers": []interface{}{map[string]interface{}{"type": "udp", "tag": "resolver", "server": "192.0.2.53"}}, "final": "resolver"}
	config["route"] = map[string]interface{}{"final": "direct", "rules": []interface{}{map[string]interface{}{"inbound": []interface{}{identity.Tag}, "action": "route", "outbound": "direct"}}, "future_route_option": true}
	config["outbounds"] = []interface{}{map[string]interface{}{"type": "direct", "tag": "direct", "future_outbound_option": map[string]interface{}{"retained": true}}}
	request := configurationTestRequest(t, before, config)
	saved, err := SaveConfiguration(request, "test")
	requireNodeTestSuccess(t, err)
	if saved.SettingsVersion != before.SettingsVersion+1 || saved.DesiredSpecRevision != 0 {
		t.Fatal("save did not record a pending authoring version", saved)
	}
	_, roundTrip := configurationTestRead(t)
	roundTripBody, _ := json.Marshal(roundTrip)
	wantBody, _ := json.Marshal(config)
	if !bytes.Equal(roundTripBody, wantBody) {
		t.Fatalf("authoring JSON was not retained\nwant %s\ngot  %s", wantBody, roundTripBody)
	}
	var node model.Node
	requireNodeTestSuccess(t, f.db.First(&node, 1).Error)
	spec, err := liveVersion(f.db, node)
	requireNodeTestSuccess(t, err)
	entry := spec.Entries[0]
	if entry.Key != identity.ConnectionKey || entry.Sources["/listen_port"].Kind != "" || entry.Sources["/tls/server_name"].Kind != "" {
		t.Fatal("edited public source was not detached, or logical identity changed", entry)
	}
	memberIDs, err := catalogMembers(f.db, node.TemplateId)
	requireNodeTestSuccess(t, err)
	var member model.NodeTemplate
	requireNodeTestSuccess(t, f.db.First(&member, memberIDs[0]).Error)
	if member.Scope != "private" || member.OwnerNodeId != 1 || member.ParentTemplateId == 0 {
		t.Fatal("node edit did not create an isolated catalog definition", member)
	}
	if _, err := SaveConfiguration(request, "test"); err == nil || err.Error() != "node_configuration_version_conflict" {
		t.Fatal("stale save was accepted", err)
	}
	f.run(t, 0)
	_, after := configurationTestRead(t)
	afterBody, _ := json.Marshal(after)
	if !bytes.Equal(afterBody, wantBody) {
		t.Fatal("materialization reverted the saved JSON", string(afterBody))
	}
	var materialized model.NodeInbound
	requireNodeTestSuccess(t, f.db.First(&materialized, identity.NodeInboundID).Error)
	if materialized.ConnectionKey != identity.ConnectionKey || !bytes.Contains(materialized.Options, []byte(`25443`)) {
		t.Fatal("materialization replaced stable identity or manual port")
	}
}

func TestConfigurationDomainDNSRulesSurviveSubsequentFormEdit(t *testing.T) {
	f := liveSetup(t, 1)
	f.run(t, 0)
	view, config := configurationTestRead(t)
	dns := map[string]interface{}{
		"servers": []interface{}{map[string]interface{}{"type": "udp", "tag": "domain-dns", "server": "192.0.2.53"}},
		"rules":   []interface{}{map[string]interface{}{"domain_suffix": []interface{}{"service.example.com"}, "action": "route", "server": "domain-dns"}},
	}
	config["dns"] = dns
	_, err := SaveConfiguration(configurationTestRequest(t, view, config), "test")
	requireNodeTestSuccess(t, err)
	f.run(t, 0)
	f.overrides(t, 0, []SpecOverride{{ConnectionKey: view.InboundIdentities[0].ConnectionKey, Path: "/listen_port", Operation: "set", Source: ValueSource{Kind: "literal", Value: json.RawMessage(`25444`)}}})
	f.run(t, 0)
	_, actual := configurationTestRead(t)
	wantDNS, _ := json.Marshal(dns)
	actualDNS, _ := json.Marshal(actual["dns"])
	if !bytes.Equal(wantDNS, actualDNS) {
		t.Fatal("an inbound form edit replaced the saved per-domain resolver policy")
	}
	in := actual["inbounds"].([]interface{})[0].(map[string]interface{})
	port, _ := json.Marshal(in["listen_port"])
	if string(port) != "25444" {
		t.Fatal("JSON did not reflect the subsequent form edit", string(port))
	}
}

func TestConfigurationPreservesGeneratedSecretsAndRejectsAccessEditing(t *testing.T) {
	f := liveSetup(t, 1)
	spec := liveSpec()
	spec.Entries[0].Options = json.RawMessage(`{"listen":"127.0.0.1","tls":{"enabled":true,"server_name":"node.example.com","reality":{"enabled":true,"handshake":{"server":"node.example.com","server_port":443}}}}`)
	delete(spec.Entries[0].Sources, "/tls/server_name")
	spec.Entries[0].Sources["/tls/reality/private_key"] = ValueSource{Kind: "node_generated", Purpose: "reality_private_key"}
	spec.Entries[0].Sources["/tls/reality/short_id"] = ValueSource{Kind: "node_generated", Purpose: "reality_short_id"}
	f.save(t, spec)
	f.run(t, 0)
	view, config := configurationTestRead(t)
	var material model.NodeGeneratedMaterial
	requireNodeTestSuccess(t, f.db.First(&material, "node_id = ? AND connection_key = ? AND purpose = ?", 1, "primary", "reality_private_key").Error)
	inbound := config["inbounds"].([]interface{})[0].(map[string]interface{})
	reality := inbound["tls"].(map[string]interface{})["reality"].(map[string]interface{})
	if reality["private_key"] != configurationManaged || bytes.Contains(view.Config, []byte(material.EncryptedValue)) {
		t.Fatal("server material was exposed")
	}
	reality["private_key"] = "replaced-private-material"
	if _, err := SaveConfiguration(configurationTestRequest(t, view, config), "test"); err == nil || !strings.Contains(err.Error(), "node_configuration_managed_field") {
		t.Fatal("managed private key change was not rejected", err)
	}
	reality["private_key"] = configurationManaged
	inbound["users"] = []interface{}{}
	if _, err := SaveConfiguration(configurationTestRequest(t, view, config), "test"); err == nil || err.Error() != "node_configuration_access_managed" {
		t.Fatal("JSON editor could take ownership of access", err)
	}
	delete(inbound, "users")
	inbound["tcp_fast_open"] = true
	_, err := SaveConfiguration(configurationTestRequest(t, view, config), "test")
	requireNodeTestSuccess(t, err)
	f.run(t, 0)
	var after model.NodeGeneratedMaterial
	requireNodeTestSuccess(t, f.db.First(&after, "node_id = ? AND connection_key = ? AND purpose = ?", 1, "primary", "reality_private_key").Error)
	if material.EncryptedValue != after.EncryptedValue {
		t.Fatal("unchanged generated material was regenerated")
	}
}

func TestConfigurationUnrelatedEditPreservesCertificateAndSNISources(t *testing.T) {
	entry := SpecEntry{Key: "primary", Name: "TLS", Protocol: "vless", Enable: true,
		Options: json.RawMessage(`{"listen_port":443,"tls":{"enabled":true}}`),
		Sources: map[string]ValueSource{
			"/tls/certificate_binding": {Kind: "node_certificate", Name: "primary"},
			"/tls/server_name":         {Kind: "node_parameter", Name: "primary_domain"},
		}}
	previous, err := objectJSON(json.RawMessage(`{"type":"vless","tag":"node-1-1","listen_port":443,"tls":{"enabled":true,"server_name":"first.example.com","certificate_path":"cert.pem","key_path":"key.pem"}}`))
	requireNodeTestSuccess(t, err)
	for i := 0; i < 16; i++ {
		body, err := json.Marshal(previous)
		requireNodeTestSuccess(t, err)
		submitted, err := objectJSON(body)
		requireNodeTestSuccess(t, err)
		submitted["tcp_fast_open"] = true
		edited, err := editConfigurationEntry(entry, previous, submitted, nil)
		requireNodeTestSuccess(t, err)
		if edited.Sources["/tls/server_name"].Kind != "node_parameter" || edited.Sources["/tls/certificate_binding"].Kind != "node_certificate" {
			t.Fatal("an unrelated edit detached a domain or certificate source")
		}
		options, err := objectJSON(edited.Options)
		requireNodeTestSuccess(t, err)
		for _, field := range []string{"/tls/server_name", "/tls/certificate_path", "/tls/key_path"} {
			if _, present := configurationOption(options, field); present {
				t.Fatal("a managed resource was frozen into literal authoring settings", field)
			}
		}
	}
}

func TestConfigurationReorderAddDeleteKeepsConnectionIdentityAndDetours(t *testing.T) {
	f := liveSetup(t, 1)
	f.run(t, 0)
	view, config := configurationTestRead(t)
	original := view.InboundIdentities[0]
	newInbound := map[string]interface{}{"type": "vless", "tag": "Additional", "listen": "127.0.0.1", "listen_port": json.Number("26443"), "detour": original.Tag, "tls": map[string]interface{}{"enabled": false}}
	config["inbounds"] = append(config["inbounds"].([]interface{}), newInbound)
	config["route"] = map[string]interface{}{"final": "direct", "rules": []interface{}{map[string]interface{}{"inbound": []interface{}{"Additional"}, "action": "route", "outbound": "direct"}}}
	saved, err := SaveConfiguration(configurationTestRequest(t, view, config), "test")
	requireNodeTestSuccess(t, err)
	if len(saved.InboundIdentities) != 2 || saved.InboundIdentities[0].NodeInboundID != original.NodeInboundID || saved.InboundIdentities[0].ConnectionKey != original.ConnectionKey {
		t.Fatal("add changed an existing connection identity", saved.InboundIdentities)
	}
	added := saved.InboundIdentities[1]
	if added.NodeInboundID == 0 || added.ConnectionKey == original.ConnectionKey || !bytes.Contains(saved.Config, []byte(added.Tag)) || bytes.Contains(saved.Config, []byte(`"inbound":["Additional"]`)) {
		t.Fatal("new native tag references were not bound to a persistent identity")
	}
	_, reordered := configurationTestRead(t)
	entries := reordered["inbounds"].([]interface{})
	entries[0], entries[1] = entries[1], entries[0]
	saved, err = SaveConfiguration(configurationTestRequest(t, saved, reordered), "test")
	requireNodeTestSuccess(t, err)
	if saved.InboundIdentities[0].ConnectionKey != added.ConnectionKey || saved.InboundIdentities[1].ConnectionKey != original.ConnectionKey {
		t.Fatal("array order was used as identity")
	}
	requireNodeTestSuccess(t, Reconcile(context.Background(), 1))
	var node model.Node
	requireNodeTestSuccess(t, f.db.First(&node, 1).Error)
	spec, err := liveVersion(f.db, node)
	requireNodeTestSuccess(t, err)
	if !bytes.Contains(spec.Entries[0].Options, []byte(`"detour":"primary"`)) {
		t.Fatal("native detour was not saved as logical connection identity")
	}
	view, config = configurationTestRead(t)
	config["inbounds"] = config["inbounds"].([]interface{})[1:]
	config["route"] = map[string]interface{}{"final": "direct"}
	_, err = SaveConfiguration(configurationTestRequest(t, view, config), "test")
	requireNodeTestSuccess(t, err)
	f.run(t, 0)
	var retired model.NodeInbound
	requireNodeTestSuccess(t, f.db.First(&retired, added.NodeInboundID).Error)
	if !retired.Retired || retired.Enable {
		t.Fatal("deleted authoring entry stayed active")
	}
}

func TestConfigurationFencesTemplateAndManagementGeneration(t *testing.T) {
	for _, field := range []string{"template_target_version", "management_generation"} {
		t.Run(field, func(t *testing.T) {
			f := liveSetup(t, 1)
			view, config := configurationTestRead(t)
			requireNodeTestSuccess(t, f.db.Model(&model.Node{}).Where("id = ?", 1).UpdateColumn(field, gorm.Expr(field+" + 1")).Error)
			if _, err := SaveConfiguration(configurationTestRequest(t, view, config), "test"); err == nil || err.Error() != "node_configuration_version_conflict" {
				t.Fatal("changed fence accepted", field)
			}
		})
	}
}

func TestConfigurationRootDeletionRemainsAuthoritativeAfterMaterialization(t *testing.T) {
	f := liveSetup(t, 1)
	f.run(t, 0)
	view, config := configurationTestRead(t)
	for _, key := range []string{"log", "route", "outbounds"} {
		delete(config, key)
	}
	config["dns"] = map[string]interface{}{"servers": []interface{}{map[string]interface{}{"type": "udp", "tag": "resolver", "server": "192.0.2.53"}}}
	_, err := SaveConfiguration(configurationTestRequest(t, view, config), "test")
	requireNodeTestSuccess(t, err)
	f.run(t, 0)
	var node model.Node
	requireNodeTestSuccess(t, f.db.First(&node, 1).Error)
	compiled, err := Compile(f.db, node)
	requireNodeTestSuccess(t, err)
	actual, err := objectJSON(compiled.Deployment.Config)
	requireNodeTestSuccess(t, err)
	for _, key := range []string{"log", "route", "outbounds"} {
		if _, present := actual[key]; present {
			t.Fatal("compilation resurrected a deleted root field", key)
		}
	}
	if _, present := actual["dns"]; !present {
		t.Fatal("the declared DNS configuration was lost")
	}
}

func TestConfigurationRejectsDraftWhenResourceProjectionChangesWithoutSettingsRevision(t *testing.T) {
	f := liveSetup(t, 1)
	f.run(t, 0)
	view, draft := configurationTestRead(t)
	// A resource controller may publish readiness independently of the node
	// authoring revision. Its unresolved fields must not detach old public SNI.
	domain := model.NodeDomainBinding{NodeId: 1, FQDN: "node.example.com", AppliedFQDN: "node.example.com", Generation: 1, State: "pending"}
	requireNodeTestSuccess(t, f.db.Create(&domain).Error)
	updated, _ := configurationTestRead(t)
	if updated.SettingsVersion != view.SettingsVersion || updated.TemplateTargetVersion != view.TemplateTargetVersion || updated.AuthoringDigest == view.AuthoringDigest {
		t.Fatal("resource state did not change the projection independently of the authoring fence")
	}
	if view.DesiredSpecRevision == 0 || updated.DesiredSpecRevision != 0 || updated.DesiredSpecDigest != "" {
		t.Fatal("a pending resource was falsely certified by the previous applied structure")
	}
	if _, err := SaveConfiguration(configurationTestRequest(t, view, draft), "test"); err == nil || err.Error() != "node_configuration_version_conflict" {
		t.Fatal("a stale resource projection was accepted as an explicit manual edit", err)
	}
	var target model.Node
	requireNodeTestSuccess(t, f.db.First(&target, 1).Error)
	if target.SettingsVersion != view.SettingsVersion {
		t.Fatal("a rejected stale projection changed authoring state")
	}
}

func TestConfigurationRepeatedLocalEditAppendsHistoryWithoutCatalogClutter(t *testing.T) {
	f := liveSetup(t, 1)
	f.run(t, 0)
	view, config := configurationTestRead(t)
	config["inbounds"].([]interface{})[0].(map[string]interface{})["tcp_fast_open"] = true
	_, err := SaveConfiguration(configurationTestRequest(t, view, config), "test")
	requireNodeTestSuccess(t, err)
	var first model.Node
	requireNodeTestSuccess(t, f.db.First(&first, 1).Error)
	ids, err := catalogMembers(f.db, first.TemplateId)
	requireNodeTestSuccess(t, err)
	if len(ids) != 1 {
		t.Fatal("expected one private inbound definition")
	}
	var private model.NodeTemplate
	requireNodeTestSuccess(t, f.db.First(&private, ids[0]).Error)
	var count int64
	requireNodeTestSuccess(t, f.db.Model(&model.NodeTemplate{}).Count(&count).Error)
	view, config = configurationTestRead(t)
	config["inbounds"].([]interface{})[0].(map[string]interface{})["tcp_fast_open"] = false
	_, err = SaveConfiguration(configurationTestRequest(t, view, config), "test")
	requireNodeTestSuccess(t, err)
	var after model.NodeTemplate
	requireNodeTestSuccess(t, f.db.First(&after, private.Id).Error)
	var currentCount int64
	requireNodeTestSuccess(t, f.db.Model(&model.NodeTemplate{}).Count(&currentCount).Error)
	if after.Version != private.Version+1 || after.ParentTemplateId != private.ParentTemplateId || count != currentCount {
		t.Fatal("local edits lost history/lineage or created unused definitions", private.Id, after.Version, count, currentCount)
	}
	view, config = configurationTestRead(t)
	if config["inbounds"].([]interface{})[0].(map[string]interface{})["tcp_fast_open"] != false {
		t.Fatal("local private version did not become the authoring source")
	}
}

func TestConfigurationRejectsDraftAfterSharedTLSProfileChanges(t *testing.T) {
	f := liveSetup(t, 2)
	profile := model.Tls{Name: "Shared policy", Server: json.RawMessage(`{"enabled":true,"server_name":"target.example.com","reality":{"enabled":true,"handshake":{"server":"target.example.com","server_port":443}}}`),
		Client: json.RawMessage(`{"utls":{"enabled":true,"fingerprint":"chrome"}}`)}
	requireNodeTestSuccess(t, f.db.Create(&profile).Error)
	spec := liveSpec()
	spec.Entries[0].TLSProfileID = profile.Id
	f.save(t, spec)
	f.run(t, 0)
	f.run(t, 1)
	view, draft := configurationTestRead(t)
	before := map[uint]uint64{}
	for _, node := range f.nodes {
		var current model.Node
		requireNodeTestSuccess(t, f.db.First(&current, node.Id).Error)
		before[current.Id] = current.SettingsVersion
	}
	profile.Client = json.RawMessage(`{"utls":{"enabled":true,"fingerprint":"firefox"}}`)
	requireNodeTestSuccess(t, f.db.Transaction(func(tx *gorm.DB) error {
		if err := QueueTLSProfileChange(tx, profile); err != nil {
			return err
		}
		return tx.Save(&profile).Error
	}))
	for _, node := range f.nodes {
		var current model.Node
		requireNodeTestSuccess(t, f.db.First(&current, node.Id).Error)
		if current.SettingsVersion != before[current.Id]+1 {
			t.Fatal("profile change did not invalidate one authoring fence per node", current.Id, current.SettingsVersion)
		}
	}
	if _, err := SaveConfiguration(configurationTestRequest(t, view, draft), "test"); err == nil || err.Error() != "node_configuration_version_conflict" {
		t.Fatal("an old draft could detach and overwrite the newer TLS policy", err)
	}
	fresh, _ := configurationTestRead(t)
	if fresh.SettingsVersion != view.SettingsVersion+1 {
		t.Fatal("fresh read did not publish the changed policy fence")
	}
}

func TestConfigurationRejectsManagedRootStateWithoutWritingHistory(t *testing.T) {
	cases := []struct {
		name     string
		outbound map[string]interface{}
		want     string
	}{
		{"internal transport", map[string]interface{}{"type": "internal_node_proxy", "tag": "untrusted", "target": "127.0.0.1:28443"}, "node_website_managed_configuration"},
		{"handshake tag", map[string]interface{}{"type": "direct", "tag": "website-handshake/forged"}, "node_website_managed_configuration"},
		{"fallback tag", map[string]interface{}{"type": "direct", "tag": "website-fallback/forged/28443"}, "node_website_managed_configuration"},
		{"placeholder", map[string]interface{}{"type": "direct", "tag": configurationManaged}, "node_configuration_access_managed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := liveSetup(t, 1)
			f.run(t, 0)
			view, config := configurationTestRead(t)
			var history int64
			requireNodeTestSuccess(t, f.db.Model(&model.NodeTemplateVersion{}).Count(&history).Error)
			config["outbounds"] = []interface{}{tc.outbound}
			if _, err := SaveConfiguration(configurationTestRequest(t, view, config), "test"); err == nil || err.Error() != tc.want {
				t.Fatal("authoring accepted runtime-owned configuration", err)
			}
			var after model.Node
			requireNodeTestSuccess(t, f.db.First(&after, 1).Error)
			var currentHistory int64
			requireNodeTestSuccess(t, f.db.Model(&model.NodeTemplateVersion{}).Count(&currentHistory).Error)
			if after.SettingsVersion != view.SettingsVersion || currentHistory != history {
				t.Fatal("rejected configuration changed authoring state or history")
			}
		})
	}
}

func TestConfigurationDeletingManagedTLSDoesNotRegenerateIdentityOrKeys(t *testing.T) {
	f := liveSetup(t, 1)
	spec := liveSpec()
	spec.Entries[0].Options = json.RawMessage(`{"listen":"127.0.0.1","tls":{"enabled":true,"server_name":"node.example.com","reality":{"enabled":true,"handshake":{"server":"node.example.com","server_port":443}}}}`)
	delete(spec.Entries[0].Sources, "/tls/server_name")
	spec.Entries[0].Sources["/tls/reality/private_key"] = ValueSource{Kind: "node_generated", Purpose: "reality_private_key"}
	spec.Entries[0].Sources["/tls/reality/short_id"] = ValueSource{Kind: "node_generated", Purpose: "reality_short_id"}
	f.save(t, spec)
	f.run(t, 0)
	view, config := configurationTestRead(t)
	identity := view.InboundIdentities[0]
	var material model.NodeGeneratedMaterial
	requireNodeTestSuccess(t, f.db.First(&material, "node_id = ? AND connection_key = ? AND purpose = ?", 1, identity.ConnectionKey, "reality_private_key").Error)
	delete(config["inbounds"].([]interface{})[0].(map[string]interface{}), "tls")
	_, err := SaveConfiguration(configurationTestRequest(t, view, config), "test")
	requireNodeTestSuccess(t, err)
	f.run(t, 0)
	view, config = configurationTestRead(t)
	if _, exists := config["inbounds"].([]interface{})[0].(map[string]interface{})["tls"]; exists {
		t.Fatal("materialization resurrected a removed managed TLS block")
	}
	// The regular node form can bind the existing generated material again.
	f.overrides(t, 0, []SpecOverride{
		{ConnectionKey: identity.ConnectionKey, Path: "/tls/enabled", Operation: "set", Source: ValueSource{Kind: "literal", Value: json.RawMessage(`true`)}},
		{ConnectionKey: identity.ConnectionKey, Path: "/tls/server_name", Operation: "set", Source: ValueSource{Kind: "literal", Value: json.RawMessage(`"node.example.com"`)}},
		{ConnectionKey: identity.ConnectionKey, Path: "/tls/reality/enabled", Operation: "set", Source: ValueSource{Kind: "literal", Value: json.RawMessage(`true`)}},
		{ConnectionKey: identity.ConnectionKey, Path: "/tls/reality/handshake", Operation: "set", Source: ValueSource{Kind: "literal", Value: json.RawMessage(`{"server":"node.example.com","server_port":443}`)}},
		{ConnectionKey: identity.ConnectionKey, Path: "/tls/reality/private_key", Operation: "set", Source: ValueSource{Kind: "node_generated", Purpose: "reality_private_key"}},
		{ConnectionKey: identity.ConnectionKey, Path: "/tls/reality/short_id", Operation: "set", Source: ValueSource{Kind: "node_generated", Purpose: "reality_short_id"}},
	})
	f.run(t, 0)
	view, config = configurationTestRead(t)
	var after model.NodeGeneratedMaterial
	requireNodeTestSuccess(t, f.db.First(&after, "node_id = ? AND connection_key = ? AND purpose = ?", material.NodeId, material.ConnectionKey, material.Purpose).Error)
	if len(view.InboundIdentities) != 1 || view.InboundIdentities[0] != identity || material.EncryptedValue != after.EncryptedValue {
		t.Fatal("optional TLS editing replaced an identity or generated credential")
	}
	options := config["inbounds"].([]interface{})[0].(map[string]interface{})
	if options["tls"].(map[string]interface{})["reality"].(map[string]interface{})["private_key"] != configurationManaged {
		t.Fatal("re-enabled feature lost its managed credential binding")
	}
}

func TestConfigurationDisablingTLSReleasesBindingsAndRejectsReplacingSecrets(t *testing.T) {
	entry := SpecEntry{Key: "primary", Protocol: "vless", Options: json.RawMessage(`{"listen_port":443,"tls":{"enabled":true,"reality":{"enabled":true}}}`), Sources: map[string]ValueSource{
		"/tls/reality/private_key": {Kind: "node_generated", Purpose: "reality_private_key"},
		"/tls/reality/short_id":    {Kind: "node_generated", Purpose: "reality_short_id"},
	}}
	previous, err := objectJSON(json.RawMessage(`{"listen_port":443,"tls":{"enabled":true,"reality":{"enabled":true,"private_key":"[managed]","short_id":["a1"]}}}`))
	requireNodeTestSuccess(t, err)
	submitted, err := objectJSON(json.RawMessage(`{"listen_port":443,"tls":{"enabled":false,"reality":{"enabled":true,"private_key":"[managed]","short_id":["a1"]}}}`))
	requireNodeTestSuccess(t, err)
	edited, err := editConfigurationEntry(entry, previous, submitted, nil)
	requireNodeTestSuccess(t, err)
	if len(edited.Sources) != 0 || bytes.Contains(edited.Options, []byte(configurationManaged)) {
		t.Fatal("disabled TLS retained a managed source or literal placeholder")
	}
	submitted["tls"].(map[string]interface{})["reality"].(map[string]interface{})["private_key"] = "replacement"
	if _, err := editConfigurationEntry(entry, previous, submitted, nil); err == nil || !strings.Contains(err.Error(), "node_configuration_managed_field") {
		t.Fatal("disabling a feature allowed replacing managed private material", err)
	}
}

func TestConfigurationRemovingCertificateFeatureDoesNotFreezeServicePaths(t *testing.T) {
	for _, tls := range []string{`null`, `{"enabled":false,"server_name":"node.example.com","certificate_path":"cert.pem","key_path":"key.pem"}`, `{"enabled":true,"server_name":"node.example.com","reality":{"enabled":true,"handshake":{"server":"target.example.com","server_port":443}}}`} {
		t.Run(tls, func(t *testing.T) {
			entry := SpecEntry{Key: "primary", Protocol: "vless", TLSProfileID: 8, Options: json.RawMessage(`{"listen_port":443,"tls":{"enabled":true}}`), Sources: map[string]ValueSource{
				"/tls/certificate_binding": {Kind: "node_certificate", Name: "primary"},
			}}
			previous, err := objectJSON(json.RawMessage(`{"listen_port":443,"tls":{"enabled":true,"server_name":"node.example.com","certificate_path":"cert.pem","key_path":"key.pem"}}`))
			requireNodeTestSuccess(t, err)
			submitted, err := objectJSON(json.RawMessage(`{"listen_port":443}`))
			requireNodeTestSuccess(t, err)
			if tls != `null` {
				value, err := objectJSON(json.RawMessage(tls))
				requireNodeTestSuccess(t, err)
				submitted["tls"] = value
			}
			edited, err := editConfigurationEntry(entry, previous, submitted, nil)
			requireNodeTestSuccess(t, err)
			if len(edited.Sources) != 0 || edited.TLSProfileID != 0 || bytes.Contains(edited.Options, []byte("cert.pem")) || bytes.Contains(edited.Options, []byte("key.pem")) {
				t.Fatal("removed certificate policy was retained or service paths became literals", string(edited.Options))
			}
		})
	}
}
