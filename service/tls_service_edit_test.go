package service

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database"
)

func TestEditTLSProfileUsedByService(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	tls := new(TlsService)
	const host = "example.test"
	requireNodeTestSuccess(t, tls.Save(db, "new", json.RawMessage(`{"name":"first","server":{},"client":{}}`), host))
	requireNodeTestSuccess(t, new(ServicesService).Save(db, "new", json.RawMessage(`{"type":"derp","tag":"relay","tls_id":1}`)))
	if err := tls.Save(db, "del", json.RawMessage("1"), host); err == nil {
		t.Fatal("deleted referenced profile")
	}
	requireNodeTestSuccess(t, tls.Save(db, "edit", json.RawMessage(`{"id":1,"name":"edited","server":{},"client":{}}`), host))
}
