package nodes

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodewebsite"
	"gorm.io/gorm"
)

const websitePortTestHost = "192.0.2.30"

func websitePortFixture(t *testing.T) (*gorm.DB, model.Node) {
	t.Helper()
	db, node, _ := fixture(t)
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	node.Website = true
	return db, node
}

func reserveWebsiteTest(t *testing.T, db *gorm.DB, node model.Node, requests []listenerRequest, occupied map[listenerSocket]bool) ([]provisionListener, error) {
	t.Helper()
	var result []provisionListener
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		result, err = reserveNodeListenerPlan(tx, node, websitePortTestHost, requests, occupied)
		return err
	})
	return result, err
}

func websiteGroupPort(t *testing.T, db *gorm.DB, node model.Node, network string) int {
	t.Helper()
	var row model.NodePortReservation
	if err := db.Where("node_id = ? AND host = ? AND connection_key = ?", node.Id, websitePortTestHost, websitePortKey(network)).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row.Port
}

func TestWebsiteReservationsRestoreCanonicalPortsAfterDisable(t *testing.T) {
	db, node := websitePortFixture(t)
	requests := []listenerRequest{
		{Key: "reality", listenerSocket: listenerSocket{Network: "tcp"}, Automatic: true, SharedMode: "reality"},
		{Key: "web", listenerSocket: listenerSocket{Network: "tcp"}, Automatic: true, SharedMode: "ws"},
		{Key: "quic", listenerSocket: listenerSocket{Network: "udp"}, Automatic: true, SharedMode: "hysteria2"},
	}
	first, err := reserveWebsiteTest(t, db, node, requests, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, []provisionListener{{"reality", "tcp", 443}, {"web", "tcp", 8443}, {"quic", "udp", 443}}) {
		t.Fatalf("canonical ports were not independent: %v", first)
	}
	for i, listener := range first {
		requests[i].Port = listener.Port
		assertWebsiteGeneratedPort(t, db, node.Id, listener)
	}
	for _, network := range []string{"tcp", "udp"} {
		if port := websiteGroupPort(t, db, node, network); port != 443 {
			t.Fatalf("shared %s port = %d", network, port)
		}
	}
	repeated, err := reserveWebsiteTest(t, db, node, requests, nil)
	if err != nil || !reflect.DeepEqual(first, repeated) {
		t.Fatalf("reapply changed canonical ports: %v %v", repeated, err)
	}
	node.Website = false
	ordinary, err := reserveWebsiteTest(t, db, node, requests, nil)
	if err != nil || !reflect.DeepEqual(first, ordinary) {
		t.Fatalf("disable did not restore canonical ports: %v %v", ordinary, err)
	}
	var groups int64
	if err := db.Model(&model.NodePortReservation{}).Where("node_id = ? AND connection_key IN ?", node.Id, []string{websiteTCPKey, websiteUDPKey}).Count(&groups).Error; err != nil || groups != 0 {
		t.Fatalf("disabled website retained group reservations: %d %v", groups, err)
	}
	node.Website = true
	if restored, err := reserveWebsiteTest(t, db, node, requests, nil); err != nil || !reflect.DeepEqual(first, restored) {
		t.Fatalf("reenable changed original ports: %v %v", restored, err)
	}
}

func assertWebsiteGeneratedPort(t *testing.T, db *gorm.DB, nodeID uint, listener provisionListener) {
	t.Helper()
	value, err := loadGeneratedValue(db, nodeID, listener.Key, "listen_port")
	if err != nil || string(value) != string(mustWebsiteJSON(t, listener.Port)) {
		t.Fatalf("canonical generated port changed: %s %v", value, err)
	}
}

func mustWebsiteJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestWebsiteReservationsChooseTCPUDPPortsIndependently(t *testing.T) {
	db, node := websitePortFixture(t)
	requests := []listenerRequest{
		{Key: "web", listenerSocket: listenerSocket{Network: "tcp"}, Automatic: true, SharedMode: "ws"},
		{Key: "quic", listenerSocket: listenerSocket{Network: "udp"}, Automatic: true, SharedMode: "hysteria2"},
	}
	occupied := map[listenerSocket]bool{{Network: "udp", Port: 443}: true}
	if _, err := reserveWebsiteTest(t, db, node, requests, occupied); err != nil {
		t.Fatal(err)
	}
	for network, expected := range map[string]int{"tcp": 443, "udp": 8443} {
		if port := websiteGroupPort(t, db, node, network); port != expected {
			t.Fatalf("shared %s port did not respect independent occupancy: %d", network, port)
		}
	}
	if _, err := reserveWebsiteTest(t, db, node, nil, nil); err != nil {
		t.Fatal(err)
	}
	if port := websiteGroupPort(t, db, node, "tcp"); port != 443 {
		t.Fatalf("existing public group moved when UDP was removed: %d", port)
	}
}

func TestWebsiteManualTCP443DoesNotMoveWhenUDP443IsBusy(t *testing.T) {
	db, node := websitePortFixture(t)
	requests := []listenerRequest{
		{Key: "web", listenerSocket: listenerSocket{Network: "tcp", Port: 443}, SharedMode: "ws"},
		{Key: "quic", listenerSocket: listenerSocket{Network: "udp"}, Automatic: true, SharedMode: "hysteria2"},
	}
	if _, err := reserveWebsiteTest(t, db, node, requests, map[listenerSocket]bool{{Network: "udp", Port: 443}: true}); err != nil {
		t.Fatal(err)
	}
	if websiteGroupPort(t, db, node, "tcp") != 443 || websiteGroupPort(t, db, node, "udp") != 8443 {
		t.Fatal("an unrelated UDP conflict changed manual TCP443")
	}
}

func TestWebsiteManualUDP443IsNotSilentlyReassigned(t *testing.T) {
	db, node := websitePortFixture(t)
	requests := []listenerRequest{{Key: "quic", listenerSocket: listenerSocket{Network: "udp", Port: 443}, SharedMode: "hysteria2"}}
	if _, err := reserveWebsiteTest(t, db, node, requests, map[listenerSocket]bool{{Network: "udp", Port: 443}: true}); !errors.Is(err, errListenerOccupied) {
		t.Fatalf("occupied manual UDP443 was silently reassigned: %v", err)
	}
}

func TestWebsiteNewAutomaticCanonicalDoesNotSkipOrDuplicateOwnedGroup(t *testing.T) {
	db, node := websitePortFixture(t)
	if _, err := reserveWebsiteTest(t, db, node, nil, nil); err != nil {
		t.Fatal(err)
	}
	requests := []listenerRequest{
		{Key: "first", listenerSocket: listenerSocket{Network: "tcp"}, Automatic: true, SharedMode: "ws"},
		{Key: "second", listenerSocket: listenerSocket{Network: "tcp"}, Automatic: true, SharedMode: "grpc"},
	}
	listeners, err := reserveWebsiteTest(t, db, node, requests, nil)
	if err != nil || !reflect.DeepEqual(listeners, []provisionListener{{"first", "tcp", 443}, {"second", "tcp", 8443}}) {
		t.Fatalf("owned group displaced or duplicated original automatic ports: %v %v", listeners, err)
	}
}

func TestWebsiteReservationsNeverAliasForeignOwners(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		t.Run(map[bool]string{false: "same-node-unrelated", true: "different-node"}[foreign], func(t *testing.T) {
			db, node := websitePortFixture(t)
			owner := node.Id
			if foreign {
				owner++
			}
			row := model.NodePortReservation{NodeId: owner, Host: websitePortTestHost, ConnectionKey: "unrelated", Network: "tcp", Port: 443}
			if err := db.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			if _, err := reserveWebsiteTest(t, db, node, nil, nil); err != nil {
				t.Fatal(err)
			}
			if port := websiteGroupPort(t, db, node, "tcp"); port != 8443 {
				t.Fatalf("group took an unrelated reservation: %d", port)
			}
			var saved model.NodePortReservation
			if err := db.First(&saved, row.Id).Error; err != nil || saved.ConnectionKey != row.ConnectionKey || saved.NodeId != owner {
				t.Fatalf("unrelated reservation was changed: %+v %v", saved, err)
			}
		})
	}
}

func TestWebsiteOccupiedGroupFailsWithoutReassigningIt(t *testing.T) {
	db, node := websitePortFixture(t)
	if _, err := reserveWebsiteTest(t, db, node, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := reserveWebsiteTest(t, db, node, nil, map[listenerSocket]bool{{Network: "tcp", Port: 443}: true}); !errors.Is(err, errListenerOccupied) {
		t.Fatalf("occupied established website group was accepted: %v", err)
	}
	if websiteGroupPort(t, db, node, "tcp") != 443 {
		t.Fatal("an established group silently moved")
	}
}

func TestWebsiteDormantCanonicalSocketIsCheckedAgainOnDisable(t *testing.T) {
	db, node := websitePortFixture(t)
	requests := []listenerRequest{{Key: "web", listenerSocket: listenerSocket{Network: "tcp", Port: 8443}, Automatic: true, SharedMode: "ws"}}
	occupied := map[listenerSocket]bool{{Network: "tcp", Port: 8443}: true}
	if _, err := reserveWebsiteTest(t, db, node, requests, occupied); err != nil {
		t.Fatalf("an unused canonical socket prevented Website: %v", err)
	}
	node.Website = false
	if _, err := reserveWebsiteTest(t, db, node, requests, occupied); !errors.Is(err, errListenerOccupied) {
		t.Fatalf("disable ignored occupied canonical socket: %v", err)
	}
	if websiteGroupPort(t, db, node, "tcp") != 443 {
		t.Fatal("failed disable lost the previous group reservation")
	}
}

func TestWebsiteRequestKeysKeepManualPortsAndExtraAnchorsSeparate(t *testing.T) {
	requests := []listenerRequest{
		{Key: "first", listenerSocket: listenerSocket{Network: "tcp", Port: 443}, Automatic: true, SharedMode: "reality"},
		{Key: "extra", listenerSocket: listenerSocket{Network: "tcp", Port: 8443}, Automatic: true, SharedMode: "reality"},
		{Key: "manual-other", listenerSocket: listenerSocket{Network: "tcp", Port: 9443}, SharedMode: "ws"},
		{Key: "manual-443", listenerSocket: listenerSocket{Network: "tcp", Port: 443}, SharedMode: "grpc"},
		{Key: "unsupported", listenerSocket: listenerSocket{Network: "udp", Port: 443}, Automatic: true},
	}
	if keys := websiteRequestKeys(requests); !reflect.DeepEqual(keys, map[string]bool{"first": true, "manual-443": true}) {
		t.Fatalf("unexpected shared selection: %v", keys)
	}
	if validateCanonicalListenerClaims(requests) == nil {
		t.Fatal("duplicate original manual sockets were silently allowed")
	}
}

func TestWebsiteRequestModeUsesEffectiveLiteralPolicy(t *testing.T) {
	entry := SpecEntry{Protocol: "vless", Options: json.RawMessage(`{"listen":"::","listen_port":443,"tls":{"enabled":true,"reality":{"enabled":true}},"transport":{"type":"ws"}}`)}
	removeTransport := []SpecOverride{{Path: "/transport", Operation: "remove"}}
	mode, err := websiteTestRequestMode(entry, removeTransport)
	if err != nil || mode != "reality" {
		t.Fatalf("effective removal was not reflected in sharing: %q %v", mode, err)
	}
	entry.Sources = map[string]ValueSource{"/tls/server_name": {Kind: "node_param", Name: "primary_domain"}, "/tls/reality/private_key": {Kind: "node_generated", Purpose: "reality_private_key"}}
	if mode, err := websiteTestRequestMode(entry, removeTransport); err != nil || mode != "reality" {
		t.Fatalf("node-owned identity made a compatible protocol ineligible: %q %v", mode, err)
	}
	entry.Sources["/listen"] = ValueSource{Kind: "node_param", Name: "node_address"}
	if mode, err := websiteTestRequestMode(entry, removeTransport); err != nil || mode != "" {
		t.Fatalf("unknown bind policy was assumed shareable: %q %v", mode, err)
	}
}

func TestWebsiteRequestModeRemovesFieldsAfterResolvingParentSource(t *testing.T) {
	entry := SpecEntry{Protocol: "vless", Options: json.RawMessage(`{"listen":"::","listen_port":443,"transport":{"type":"ws"}}`),
		Sources: map[string]ValueSource{"/tls": {Kind: "literal", Value: json.RawMessage(`{"enabled":true,"reality":{"enabled":true}}`)}}}
	mode, err := websiteTestRequestMode(entry, []SpecOverride{{Path: "/tls/reality", Operation: "remove"}})
	if err != nil || mode != "ws" {
		t.Fatalf("a removed REALITY field was restored by a parent source: %q %v", mode, err)
	}
}

func TestChangedListenersChecksRestoredCanonicalAndBothNetworks(t *testing.T) {
	config := mustWebsiteJSON(t, map[string]any{nodewebsite.ConfigKey: nodewebsite.Settings{Domain: "node.example.com", CertificatePath: "managed:primary", KeyPath: "managed:primary", Shared: []string{serverTag(1, 7)}, PublicPort: 443}})
	snapshot := Snapshot{Node: Publication{Id: 1}, Inbounds: []model.NodeInbound{{Id: 7, ConnectionKey: "web"}},
		ListenerPlan: []provisionListener{{"web", "tcp", 8443}, {websiteTCPKey, "tcp", 443}, {"both", "tcp", 9443}, {"both", "udp", 9443}}, Deployment: structureSnapshot{Config: config}}
	node := model.Node{Website: true, AppliedSnapshot: mustWebsiteJSON(t, snapshot)}
	requests := []listenerRequest{{Key: "web", listenerSocket: listenerSocket{Network: "tcp", Port: 8443}, Automatic: true, SharedMode: "ws"}, {Key: "both", listenerSocket: listenerSocket{Network: "both", Port: 9443}}}
	if changes := changedListeners(node, requests); len(changes) != 0 {
		t.Fatalf("unchanged canonical or dual-network sockets were reprobed: %v", changes)
	}
	node.Website = false
	if changes := changedListeners(node, requests); len(changes) != 1 || changes[0].Key != "web" {
		t.Fatalf("restored canonical socket escaped inspection: %v", changes)
	}
	node.Website = true
	requests[0].SharedMode = ""
	if changes := changedListeners(node, requests); len(changes) != 1 || changes[0].Key != "web" {
		t.Fatalf("protocol leaving shared mode escaped inspection: %v", changes)
	}
}

func TestWebsiteListenerPlanRetainsCanonicalAndGroupReservations(t *testing.T) {
	db, node := websitePortFixture(t)
	requests := []listenerRequest{{Key: "fixture", listenerSocket: listenerSocket{Network: "tcp", Port: 14443}}}
	if _, err := reserveWebsiteTest(t, db, node, requests, nil); err != nil {
		t.Fatal(err)
	}
	node.Address = "https://" + websitePortTestHost + ":16500"
	if err := db.Save(&node).Error; err != nil {
		t.Fatal(err)
	}
	var inbounds []model.NodeInbound
	if err := db.Where("node_id = ?", node.Id).Find(&inbounds).Error; err != nil {
		t.Fatal(err)
	}
	plan, err := captureListenerPlan(db, node, inbounds)
	if err != nil || !reflect.DeepEqual(plan, []provisionListener{{"fixture", "tcp", 14443}, {websiteTCPKey, "tcp", 443}}) {
		t.Fatalf("snapshot did not preserve original and shared plans: %v %v", plan, err)
	}
	obsolete := model.NodePortReservation{NodeId: node.Id, Host: websitePortTestHost, ConnectionKey: "obsolete", Network: "tcp", Port: 9443}
	if err := db.Create(&obsolete).Error; err != nil {
		t.Fatal(err)
	}
	if err := retireObservedReservations(db, node.Id, Snapshot{ListenerPlan: plan}); err != nil {
		t.Fatal(err)
	}
	var rows []model.NodePortReservation
	if err := db.Where("node_id = ?", node.Id).Order("port").Find(&rows).Error; err != nil || len(rows) != 2 || rows[0].ConnectionKey != websiteTCPKey || rows[1].ConnectionKey != "fixture" {
		t.Fatalf("retirement removed a live reservation or retained an obsolete one: %+v %v", rows, err)
	}
}

func websiteTestRequestMode(entry SpecEntry, overrides []SpecOverride) (string, error) {
	options, _, err := websiteRequestOptions(entry, overrides)
	if err != nil || options == nil {
		return "", err
	}
	return nodewebsite.SharedMode(options), nil
}

func TestWebsiteRealitySelectionRequiresDisjointAuthenticationSets(t *testing.T) {
	requests := []listenerRequest{
		{Key: "first", Automatic: true, SharedMode: "reality", RealityAuth: []string{"key-a/id-1", "key-a/id-2"}},
		{Key: "overlap", Automatic: true, SharedMode: "reality", RealityAuth: []string{"key-a/id-2", "key-a/id-3"}},
		{Key: "disjoint-id", Automatic: true, SharedMode: "reality", RealityAuth: []string{"key-a/id-3"}},
		{Key: "disjoint-key", Automatic: true, SharedMode: "reality", RealityAuth: []string{"key-b/id-1"}},
		{Key: "unknown", Automatic: true, SharedMode: "reality"},
		{Key: "shadowtls", Automatic: true, SharedMode: "shadowtls"},
		{Key: "extra-shadowtls", Automatic: true, SharedMode: "shadowtls"},
		{Key: "trojan", Automatic: true, SharedMode: "trojan"},
		{Key: "web", Automatic: true, SharedMode: "ws"},
	}
	want := map[string]bool{"first": true, "disjoint-id": true, "disjoint-key": true, "shadowtls": true, "trojan": true, "web": true}
	if got := websiteRequestKeys(requests); !reflect.DeepEqual(got, want) {
		t.Fatal("the controller merged overlapping or unknown REALITY credentials", got)
	}
	unknownFirst := append([]listenerRequest{{Key: "unknown", Automatic: true, SharedMode: "reality"}}, requests[:4]...)
	if got := websiteRequestKeys(unknownFirst); !reflect.DeepEqual(got, map[string]bool{"unknown": true}) {
		t.Fatal("an unresolved REALITY stage was merged with other authentication sets", got)
	}
	manual := []listenerRequest{
		{Key: "manual-other", listenerSocket: listenerSocket{Network: "tcp", Port: 9443}, SharedMode: "reality", RealityAuth: []string{"same"}},
		{Key: "automatic", Automatic: true, SharedMode: "reality", RealityAuth: []string{"same"}},
	}
	if got := websiteRequestKeys(manual); !reflect.DeepEqual(got, map[string]bool{"automatic": true}) {
		t.Fatal("an unrelated manual socket consumed a shared authentication identity", got)
	}
}

func websiteAuthEntry(key string) SpecEntry {
	return SpecEntry{Key: key, Protocol: "vless", Enable: true, Options: json.RawMessage(`{"listen":"::","tls":{"enabled":true,"reality":{"enabled":true}}}`), Sources: map[string]ValueSource{
		"/listen_port":             {Kind: "node_generated", Purpose: "listen_port"},
		"/tls/reality/private_key": {Kind: "node_generated", Purpose: "reality_private_key"},
		"/tls/reality/short_id":    {Kind: "node_generated", Purpose: "reality_short_id"},
	}}
}

func websiteGeneratedCount(t *testing.T, db *gorm.DB, nodeID uint) int64 {
	t.Helper()
	var count int64
	requireNodeTestSuccess(t, db.Model(&model.NodeGeneratedMaterial{}).Where("node_id = ?", nodeID).Count(&count).Error)
	return count
}

func TestWebsiteRealityAuthPreflightDoesNotGenerateMaterial(t *testing.T) {
	db, node := websitePortFixture(t)
	before := websiteGeneratedCount(t, db, node.Id)
	requests, err := listenerRequests(db, node, TemplateSpec{Entries: []SpecEntry{websiteAuthEntry("first"), websiteAuthEntry("second")}}, nil)
	requireNodeTestSuccess(t, err)
	if len(requests) != 2 || len(requests[0].RealityAuth) != 1 || len(requests[1].RealityAuth) != 1 || reflect.DeepEqual(requests[0].RealityAuth, requests[1].RealityAuth) {
		t.Fatal("fresh per-connection identities were not disjoint", requests)
	}
	if got := websiteRequestKeys(requests); len(got) != 2 {
		t.Fatal("independent generated keys could not share the public listener", got)
	}
	if after := websiteGeneratedCount(t, db, node.Id); before != after {
		t.Fatal("a preflight read generated private keys or short IDs", before, after)
	}
}

func TestWebsiteRealityAuthPreflightUsesCanonicalStoredCredentials(t *testing.T) {
	db, node := websitePortFixture(t)
	firstKey := make([]byte, 32)
	secondEncoding := append([]byte(nil), firstKey...)
	secondEncoding[0], secondEncoding[31] = 7, 128 // Different encodings of the same clamped X25519 key.
	for _, fixture := range []struct {
		key     string
		private []byte
		short   string
	}{
		{"first", firstKey, "aa"},
		{"overlap", secondEncoding, "AA00"},
		{"disjoint", firstKey, "bb"},
	} {
		requireNodeTestSuccess(t, storeGeneratedValue(db, node.Id, fixture.key, "reality_private_key", mustWebsiteJSON(t, base64.RawURLEncoding.EncodeToString(fixture.private))))
		requireNodeTestSuccess(t, storeGeneratedValue(db, node.Id, fixture.key, "reality_short_id", mustWebsiteJSON(t, []string{fixture.short})))
	}
	before := websiteGeneratedCount(t, db, node.Id)
	requests, err := listenerRequests(db, node, TemplateSpec{Entries: []SpecEntry{websiteAuthEntry("first"), websiteAuthEntry("overlap"), websiteAuthEntry("disjoint")}}, nil)
	requireNodeTestSuccess(t, err)
	if !reflect.DeepEqual(requests[0].RealityAuth, requests[1].RealityAuth) || reflect.DeepEqual(requests[0].RealityAuth, requests[2].RealityAuth) {
		t.Fatal("auth matching compared raw encodings instead of effective private key/short ID", requests)
	}
	if got := websiteRequestKeys(requests); !reflect.DeepEqual(got, map[string]bool{"first": true, "disjoint": true}) {
		t.Fatal("overlapping stored authentication stages were merged", got)
	}
	overrides := map[string][]SpecOverride{"overlap": {{Path: "/tls/reality/short_id", Operation: "set", Source: ValueSource{Kind: "literal", Value: mustWebsiteJSON(t, []string{"bb"})}}}}
	requests, err = listenerRequests(db, node, TemplateSpec{Entries: []SpecEntry{websiteAuthEntry("first"), websiteAuthEntry("overlap"), websiteAuthEntry("disjoint")}}, overrides)
	requireNodeTestSuccess(t, err)
	if got := websiteRequestKeys(requests); !reflect.DeepEqual(got, map[string]bool{"first": true, "overlap": true}) {
		t.Fatal("authentication selection ignored a node-local short ID override", got)
	}
	if after := websiteGeneratedCount(t, db, node.Id); before != after {
		t.Fatal("reading actual credentials changed generated material", before, after)
	}
}

func TestWebsiteRealityUnknownParentPolicyIsNotAssumedShareable(t *testing.T) {
	entry := websiteAuthEntry("unknown-policy")
	entry.Sources["/tls/reality"] = ValueSource{Kind: "profile", Name: "dynamic"}
	if mode, err := websiteTestRequestMode(entry, nil); err != nil || mode != "" {
		t.Fatal("a dynamic parent of the REALITY enable flag was trusted", mode, err)
	}
}

func TestWebsiteSharingRechecksMaterializedAuthWithoutAddingExcludedStages(t *testing.T) {
	key := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	options := mustWebsiteJSON(t, map[string]any{"listen": "::", "listen_port": 443, "tls": map[string]any{"enabled": true, "reality": map[string]any{"enabled": true, "private_key": key, "short_id": []string{"aa"}}}})
	inbounds := []model.NodeInbound{
		{ConnectionKey: "first", Type: "vless", Options: options},
		{ConnectionKey: "changed", Type: "vless", Options: options},
		{ConnectionKey: "excluded", Type: "vless", Options: options},
	}
	requests := []listenerRequest{
		{Key: "first", Automatic: true, SharedMode: "reality", RealityAuth: []string{"fresh-first"}},
		{Key: "changed", Automatic: true, SharedMode: "reality", RealityAuth: []string{"fresh-second"}},
		{Key: "excluded", Automatic: true, SharedMode: "reality"},
	}
	keys := websiteRequestKeys(requests)
	if err := filterWebsiteSharing(requests, keys, inbounds); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(keys, map[string]bool{"first": true}) {
		t.Fatal("publication trusted stale preflight identity or added an excluded stage", keys)
	}
}
