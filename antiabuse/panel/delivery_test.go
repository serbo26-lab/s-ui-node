package panel

import (
	"net/netip"
	"testing"
	"time"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/antiabuse/wire"
	"github.com/alireza0/s-ui/database/model"
)

func TestJournalRecordsFirstAppliedRestrictionAndRelease(t *testing.T) {
	store := newStore(t)
	if err := store.db.AutoMigrate(&model.Client{}); err != nil {
		t.Fatal(err)
	}
	if err := store.db.Create(&model.Client{Id: 1, Name: "synthetic", CreatedAt: 100}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	controller := &Controller{store: store, now: func() time.Time { return now }}
	w := &work{clients: map[string]uint{"1:100": 1, "2:200": 2}}
	view := &statusView{clients: map[uint]ClientStatus{
		1: {ClientID: 1, Denied: 1},
		2: {ClientID: 2, Applied: true},
	}}
	denied := []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32")}
	rules := map[string][]wire.Rule{
		"local":  {{Client: "1:100", Denied: denied}, {Client: "2:200"}},
		"node:1": {{Client: "1:100", Denied: denied}},
	}
	controller.recordEvents(w, rules, view)
	if records, err := store.Events(0, 100); err != nil || len(records) != 0 {
		t.Fatalf("initial empty or unconfirmed status entered the journal: %+v, %v", records, err)
	}
	view.clients[1] = ClientStatus{ClientID: 1, Applied: true, Denied: 1}
	controller.recordEvents(w, rules, view)
	controller.recordEvents(w, rules, view)
	view.clients[1] = ClientStatus{ClientID: 1, Applied: true}
	rules["local"][0].Denied = nil
	rules["node:1"][0].Denied = []netip.Prefix{}
	controller.recordEvents(w, rules, view)
	controller.recordEvents(w, rules, view)
	rows, err := store.Events(0, 100)
	if err != nil || len(rows) != 2 || rows[0].Denied != 0 || rows[1].Denied != 1 {
		t.Fatalf("first confirmed restriction and release should appear once: %+v, %v", rows, err)
	}
	if rows[1].Code != ipmodel.ExcessEvent || rows[0].Code != "admission_changed" {
		t.Fatal("expected excess and release event")
	}
	for _, event := range rows {
		if event.ClientID != 1 || event.CreatedAt != 100 {
			t.Fatalf("wrong admission event: %+v", event)
		}
	}
}
