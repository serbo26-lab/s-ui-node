package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestLocalOnlyCredentials(t *testing.T) {
	db := nodeAssignmentDB(t)
	requireNodeTestSuccess(t, db.Model(&model.Inbound{}).Where("id = ?", 21).Updates(map[string]any{"type": "vless", "addrs": []byte("[]"), "out_json": []byte("{}")}).Error)
	row := map[string]any{"name": "local-only", "config": map[string]any{}, "inbounds": []uint{21}, "links": []any{}, "enable": true, "ensureLocalCredentials": true}
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", row))
	read := func() string {
		var card model.Client
		requireNodeTestSuccess(t, db.First(&card, 1).Error)
		var config map[string]map[string]any
		requireNodeTestSuccess(t, json.Unmarshal(card.Config, &config))
		uuid, _ := config["vless"]["uuid"].(string)
		if uuid == "" {
			t.Fatal("missing local credentials")
		}
		var links []map[string]string
		requireNodeTestSuccess(t, json.Unmarshal(card.Links, &links))
		if len(links) != 1 || !strings.Contains(links[0]["uri"], "vless://"+uuid+"@") {
			t.Fatal("local link does not contain the generated identity")
		}
		return uuid
	}
	original := read()
	row["id"] = 1
	requireNodeTestSuccess(t, saveWholeClient(t, db, "editbulk", []any{row}))
	if original != read() {
		t.Fatal("rotated credentials")
	}
	row["inbounds"] = []uint{}
	requireNodeTestSuccess(t, saveWholeClient(t, db, "editbulk", []any{row}))
	var cleared model.Client
	requireNodeTestSuccess(t, db.First(&cleared, 1).Error)
	if string(cleared.Links) != "[]" {
		t.Fatal("local link survived explicit removal")
	}
	row["inbounds"] = []uint{999}
	if saveWholeClient(t, db, "editbulk", []any{row}) == nil {
		t.Fatal("accepted missing inbound")
	}
}

func TestLocalOnlyCredentialsRequireOptIn(t *testing.T) {
	db := nodeAssignmentDB(t)
	requireNodeTestSuccess(t, db.Model(&model.Inbound{}).Where("id = ?", 21).Updates(map[string]any{"type": "vless", "addrs": []byte("[]"), "out_json": []byte("{}")}).Error)
	row := map[string]any{"name": "api-only", "config": map[string]any{}, "inbounds": []uint{21}, "links": []any{}, "enable": true}
	requireNodeTestSuccess(t, saveWholeClient(t, db, "new", row))
	var card model.Client
	requireNodeTestSuccess(t, db.First(&card, 1).Error)
	var config map[string]map[string]any
	requireNodeTestSuccess(t, json.Unmarshal(card.Config, &config))
	if len(config) != 0 {
		t.Fatal("unrequested credentials were generated")
	}
}
