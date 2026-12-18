package service

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/sagernet/sing-box/adapter"
)

func TestCreateDoesNotOverwriteExistingClient(t *testing.T) {
	for _, act := range []string{"new", "addbulk"} {
		t.Run(act, func(t *testing.T) {
			db := clientTestDB(t)
			old := createClient(t, db, &model.Client{Name: "A", Up: 36, Down: 92, Remark: "keep", Enable: false})
			entry := ipClientPayload()
			entry["id"] = old.Id
			var payload any = entry
			if act == "addbulk" {
				payload = []any{map[string]any{"name": "new-row", "inbounds": []uint{}, "config": map[string]any{}}, entry}
			}
			err := saveIPClient(t, db, act, payload)
			var count int64
			requireNodeTestSuccess(t, db.Model(&model.Client{}).Count(&count).Error)
			if err == nil || count != 1 {
				t.Fatalf("collision was not atomic, err=%v rows=%d", err, count)
			}
			got := reload(t, db, old.Id)
			if got.Name != old.Name || got.Up != old.Up || got.Down != old.Down || got.Enable != old.Enable || got.Remark != old.Remark {
				t.Errorf("collision err=%v, got name=%q up=%d down=%d enabled=%v remark=%q", err, got.Name, got.Up, got.Down, got.Enable, got.Remark)
			}
		})
	}
}

func TestDeleteInboundKeepsForeignRows(t *testing.T) {
	db := clientTestDB(t)
	old := createClient(t, db, &model.Client{Name: "A", Inbounds: json.RawMessage("[7]"), Links: json.RawMessage(`[{"type":"local","remark":"same","uri":"native"},{"type":"external","remark":"same","uri":"test-manual"}]`)})
	err := (&ClientService{}).UpdateClientsOnInboundDelete(db, 7, "same")
	if err != nil {
		t.Fatal(err)
	}
	got := reload(t, db, old.Id)
	if !bytes.Contains(got.Links, []byte("test-manual")) || bytes.Contains(got.Links, []byte("native")) {
		t.Errorf("foreign link lost or local remained: %s", got.Links)
	}
	if !bytes.Equal(got.Inbounds, []byte("[]")) {
		t.Errorf("unexpected empty inbounds: %s", got.Inbounds)
	}
}

func TestChangesConcurrentReaders(t *testing.T) {
	s := &ConfigService{}
	prev := lastUpdate.Swap(0)
	t.Cleanup(func() { lastUpdate.Store(prev) })
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = s.CheckChanges("1"); MarkChanged(10); _ = ChangeStamp() }()
	}
	wg.Wait()
}

func TestLocalNullableCounters(t *testing.T) {
	lifecycleService(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, db.Create(&model.Inbound{Id: 1, Type: "http", Tag: "in", Enable: true, Options: json.RawMessage("{}")}).Error)
	client := createClient(t, db, &model.Client{Name: "local", Volume: 7, Enable: true, Inbounds: json.RawMessage("[1]"), Config: json.RawMessage(`{"http":{"username":"local"}}`)})
	requireNodeTestSuccess(t, db.Model(client).Updates(map[string]any{"up": nil, "down": nil}).Error)
	requireNodeTestSuccess(t, startPanelCore([]byte(`{"log":{"disabled":true},"inbounds":[]}`)))
	defer corePtr.Stop()
	st := corePtr.GetInstance().SessionTracker()
	left, right := net.Pipe()
	defer right.Close()
	c := st.RoutedConnection(t.Context(), left, adapter.InboundContext{Inbound: "in", User: "local"}, nil, nil)
	defer c.Close()
	go func() { _, _ = right.Write([]byte("payload")) }()
	_, err := io.ReadFull(c, make([]byte, 7))
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, (&StatsService{}).SaveStats(false, 100))
	got := reload(t, db, client.Id)
	if got.Up+got.Down != 7 || !got.QuotaReached() {
		t.Errorf("NULL counters ignored: %d / %d, quota=%v", got.Up, got.Down, got.QuotaReached())
	}
}

func TestClientRejectsMalformedLinkReplacements(t *testing.T) {
	_, original := importedClientFixture(t)
	db := database.GetDB()
	for _, raw := range []string{"null", "[null]", "[{}]", `[{"type":"external","uri":42}]`} {
		edit := original
		edit.Links = json.RawMessage(raw)
		if err := saveIPClient(t, db, "edit", edit); err == nil {
			t.Errorf("accepted malformed links %s", raw)
		}
	}
	if err := saveIPClient(t, db, "addbulk", []any{ipClientPayload(), nil}); err == nil {
		t.Error("accepted a null bulk client")
	}
	if !bytes.Equal(reload(t, db, original.Id).Links, original.Links) {
		t.Fatal("malformed edit replaced existing links")
	}
	requireNodeTestSuccess(t, db.Model(&original).Update("links", json.RawMessage("[null]")).Error)
	if err := (&ClientService{}).UpdateClientsOnInboundDelete(db, 7, "local"); err == nil {
		t.Error("malformed stored links silently removed")
	}
	got := reload(t, db, original.Id)
	if string(got.Links) != "[null]" || string(got.Inbounds) != "[7]" {
		t.Fatal("invalid links caused partial mutation")
	}
}

func TestClientInboundLinksPreserveSameNamedSubscriptions(t *testing.T) {
	_, client := importedClientFixture(t)
	db := database.GetDB()
	client.Links = json.RawMessage(`[{"type":"sub","remark":"local","uri":"https://manual.test"}]`)
	client.Inbounds = json.RawMessage("[]")
	requireNodeTestSuccess(t, db.Save(&client).Error)
	s := &ClientService{}
	requireNodeTestSuccess(t, s.UpdateClientsOnInboundAdd(db, "1", 7, "example.test"))
	got := reload(t, db, client.Id)
	if !bytes.Contains(got.Links, []byte("manual.test")) || !bytes.Contains(got.Links, []byte("example.test")) {
		t.Fatal("add discarded same-name subscription")
	}
	requireNodeTestSuccess(t, s.UpdateClientsOnInboundDelete(db, 7, "local"))
	got = reload(t, db, client.Id)
	if !bytes.Contains(got.Links, []byte("manual.test")) || bytes.Contains(got.Links, []byte("example.test")) {
		t.Fatal("delete discarded same-name subscription")
	}
}

func TestNullableCounterDelayAndGlobalReset(t *testing.T) {
	db := clientTestDB(t)
	client := createClient(t, db, &model.Client{Name: "legacy", Enable: true, Down: 9, DelayStart: true, ResetDays: 1})
	requireNodeTestSuccess(t, db.Model(client).Update("up", nil).Error)
	s := &ClientService{}
	_, err := s.ResetClients(db, 100)
	requireNodeTestSuccess(t, err)
	got := reload(t, db, client.Id)
	if got.DelayStart || got.Expiry != 86500 {
		t.Fatal("missed delayed start with one NULL counter")
	}
	requireNodeTestSuccess(t, db.Model(client).Update("up", nil).Error)
	_, err = s.ResetAllClientsTraffic()
	requireNodeTestSuccess(t, err)
	got = reload(t, db, client.Id)
	if got.TotalDown != 9 || got.Down != 0 || got.TotalUp != 0 {
		t.Fatal("global reset failed with a NULL counter")
	}
}

func TestClientCreationAllocatesFreshIDs(t *testing.T) {
	db := clientTestDB(t)
	var schema string
	requireNodeTestSuccess(t, db.Raw("SELECT sql FROM sqlite_master WHERE type='table' AND name='clients'").Scan(&schema).Error)
	if !strings.Contains(strings.ToUpper(schema), "AUTOINCREMENT") {
		t.Fatal("client IDs may be recycled")
	}
	old := createClient(t, db, &model.Client{Name: "retired", Id: 75})
	requireNodeTestSuccess(t, db.Delete(old).Error)
	for _, action := range []string{"new", "addbulk"} {
		for _, id := range []any{nil, old.Id, 99, "0", -1, 0.5} {
			row := ipClientPayload()
			row["id"] = id
			var payload any = row
			if action == "addbulk" {
				payload = []any{row}
			}
			if err := saveIPClient(t, db, action, payload); err == nil {
				t.Errorf("%s accepted id %v", action, id)
			}
		}
	}
	row := ipClientPayload()
	row["id"] = 0
	requireNodeTestSuccess(t, saveIPClient(t, db, "new", row))
	row["name"] = "zero-bulk"
	missing := ipClientPayload()
	missing["name"] = "missing-bulk"
	requireNodeTestSuccess(t, saveIPClient(t, db, "addbulk", []any{row, missing}))
	var rows []model.Client
	requireNodeTestSuccess(t, db.Order("id").Find(&rows).Error)
	if len(rows) != 3 || rows[0].Id <= old.Id || rows[1].Id <= rows[0].Id || rows[2].Id <= rows[1].Id {
		t.Fatal("SQLite failed to allocate fresh identities")
	}
}
