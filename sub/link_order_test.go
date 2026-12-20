package sub

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
)

func TestSubscriptionKeepsLocalLinkOrder(t *testing.T) {
	antiProbingDB(t)
	db := database.GetDB()
	inbounds := []model.Inbound{
		{Id: 1, Type: "http", Tag: "first", Enable: true, Options: json.RawMessage(`{"listen_port":8001}`), Addrs: json.RawMessage("[]")},
		{Id: 2, Type: "http", Tag: "second", Enable: true, Options: json.RawMessage(`{"listen_port":8002}`), Addrs: json.RawMessage("[]")},
	}
	if err := db.Create(&inbounds).Error; err != nil {
		t.Fatal(err)
	}
	clients := &service.ClientService{}
	const host = "panel.example"
	_, err := clients.Save(db, "new", json.RawMessage(`{
		"name":"sample","enable":true,"inbounds":[1],
		"config":{"http":{"username":"sample","password":"fixture"}},
		"links":[{"type":"external","remark":"second","uri":"http://manual.example:8003#manual"}]
	}`), host)
	if err != nil {
		t.Fatal(err)
	}
	checkSubscriptionTags(t, "sample", "first", "manual")
	if err := clients.UpdateClientsOnInboundAdd(db, "1", 2, host); err != nil {
		t.Fatal(err)
	}
	checkSubscriptionTags(t, "sample", "first", "second", "manual")
	inbounds[1].Tag = "renamed"
	inbounds[1].Addrs = json.RawMessage(`[
		{"server":"one.example","server_port":8002,"remark":"-1"},
		{"server":"two.example","server_port":8002,"remark":"-2"}
	]`)
	if err := db.Save(&inbounds[1]).Error; err != nil {
		t.Fatal(err)
	}
	if err := clients.UpdateLinksByInboundChange(db, &[]model.Inbound{inbounds[1]}, host, "second"); err != nil {
		t.Fatal(err)
	}
	checkSubscriptionTags(t, "sample", "first", "renamed-1", "renamed-2", "manual")
	if err := clients.UpdateLinksByInboundChange(db, &inbounds, host, ""); err != nil {
		t.Fatal(err)
	}
	checkSubscriptionTags(t, "sample", "first", "renamed-1", "renamed-2", "manual")
	if err := clients.UpdateClientsOnInboundDelete(db, 2, "renamed"); err != nil {
		t.Fatal(err)
	}
	checkSubscriptionTags(t, "sample", "first", "manual")
}

func checkSubscriptionTags(t *testing.T, client string, want ...string) {
	t.Helper()
	result, _, err := (&SubService{}).GetSubs(client)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(*result)
	if err != nil {
		t.Fatal(err)
	}
	var tags []string
	for _, raw := range strings.Split(string(decoded), "\n") {
		link, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		tags = append(tags, link.Fragment)
	}
	if !slices.Equal(tags, want) {
		t.Errorf("subscription order %v, want %v", tags, want)
	}
}
