package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestRouteReferencesStoppedDependencies(t *testing.T) {
	for _, tc := range []struct {
		name, kind, options string
	}{
		{"detour", "http", `{"server":"127.0.0.1","server_port":18999,"detour":"mid"}`},
		{"selector", "selector", `{"outbounds":["direct","mid"]}`},
		{"urltest", "urltest", `{"outbounds":["mid"],"url":"http://127.0.0.1:18999/"}`},
		{"endpoint detour", "wireguard", `{"detour":"mid"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkStoppedDependency(t, tc.kind, tc.options)
		})
	}
}

func checkStoppedDependency(t *testing.T, kind, options string) {
	t.Helper()
	lifecycleService(t)
	db := database.GetDB()
	setFullConfig(t, `{"log":{"disabled":true}}`)
	mid := model.Outbound{Tag: "mid", Type: "http", Options: json.RawMessage(`{"server":"127.0.0.1","server_port":18998}`)}
	requireNodeTestSuccess(t, db.Create(&mid).Error)
	source := "outbound"
	if kind == "wireguard" {
		source = "endpoint"
		requireNodeTestSuccess(t, db.Create(&model.Endpoint{Tag: "exit", Type: kind, Options: json.RawMessage(options)}).Error)
	} else {
		requireNodeTestSuccess(t, db.Create(&model.Outbound{Tag: "exit", Type: kind, Options: json.RawMessage(options)}).Error)
	}
	if corePtr.IsRunning() {
		t.Fatal("expected a stopped core")
	}
	var outbounds OutboundService
	var endpoints EndpointService
	edit := map[string]any{"id": mid.Id, "type": "http", "tag": "mid", "server": "127.0.0.1", "server_port": 18997}
	requireNodeTestSuccess(t, outbounds.Save(db, "edit", mustJSON(t, edit)))
	edit["tag"] = "renamed"
	for _, err := range []error{outbounds.Save(db, "edit", mustJSON(t, edit)), outbounds.Save(db, "del", mustJSON(t, "mid"))} {
		if err == nil || !strings.Contains(err.Error(), source+" [exit]") {
			t.Fatalf("expected the dependent object in the error, got %v", err)
		}
	}
	var kept model.Outbound
	requireNodeTestSuccess(t, db.Where("tag = ?", mid.Tag).First(&kept).Error)
	if kept.Id != mid.Id {
		t.Fatal("the referenced row was replaced")
	}
	if source == "endpoint" {
		requireNodeTestSuccess(t, endpoints.Save(db, "del", mustJSON(t, "exit")))
	} else {
		requireNodeTestSuccess(t, outbounds.Save(db, "del", mustJSON(t, "exit")))
	}
	requireNodeTestSuccess(t, outbounds.Save(db, "edit", mustJSON(t, edit)))
	requireNodeTestSuccess(t, outbounds.Save(db, "del", mustJSON(t, "renamed")))
}

func TestRouteReferencesEndpointMember(t *testing.T) {
	lifecycleService(t)
	db := database.GetDB()
	setFullConfig(t, `{}`)
	wg := model.Endpoint{Type: "wireguard", Tag: "wg", Options: json.RawMessage(`{}`)}
	requireNodeTestSuccess(t, db.Create(&wg).Error)
	requireNodeTestSuccess(t, db.Create(&model.Outbound{Type: "selector", Tag: "group", Options: json.RawMessage(`{"outbounds":["wg"]}`)}).Error)
	var endpoints EndpointService
	edit := mustJSON(t, map[string]any{"id": wg.Id, "type": wg.Type, "tag": "other"})
	for _, err := range []error{endpoints.Save(db, "edit", edit), endpoints.Save(db, "del", mustJSON(t, wg.Tag))} {
		if err == nil || !strings.Contains(err.Error(), "outbound [group]") {
			t.Fatalf("expected a reference to the selector, got %v", err)
		}
	}
}

func TestRouteReferencesMatchOnlyDialTargets(t *testing.T) {
	lifecycleService(t)
	db := database.GetDB()
	setFullConfig(t, `{}`)
	requireNodeTestSuccess(t, db.Create(&[]model.Outbound{
		{Tag: "mid", Type: "http", Options: json.RawMessage(`{"detour":"mid"}`)},
		{Tag: "other", Type: "http", Options: json.RawMessage(`{"headers":{"detour":"mid"},"server":"mid","detour":"mid2"}`)},
		{Tag: "group", Type: "selector", Options: json.RawMessage(`{"outbounds":["Mid","mid2"]}`)},
		{Tag: "auto", Type: "urltest", Options: json.RawMessage(`{"default":"mid"}`)},
	}).Error)
	requireNodeTestSuccess(t, db.Create(&model.Endpoint{Tag: "listen", Type: "openvpn-server", Options: json.RawMessage(`{"detour":"mid"}`)}).Error)
	requireNodeTestSuccess(t, checkRouteReferences(db, "outbound", "mid"))

	requireNodeTestSuccess(t, db.Create(&model.Outbound{Tag: "selected", Type: "selector", Options: json.RawMessage(`{"default":"mid"}`)}).Error)
	err := checkRouteReferences(db, "outbound", "mid")
	if err == nil || !strings.Contains(err.Error(), "outbound [selected]") {
		t.Fatalf("expected a reference from the selector default, got %v", err)
	}
}
