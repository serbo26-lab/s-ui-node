package service

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database"
)

func TestMissingLocalTLSReference(t *testing.T) {
	lifecycleService(t)
	db := database.GetDB()
	in := json.RawMessage(`{"type":"vless","tag":"in","tls_id":99,"listen_port":49443}`)
	if err := new(InboundService).Save(db, "new", in, "", "example.test"); err == nil {
		t.Error("accepted a missing inbound TLS reference")
	}
	srv := json.RawMessage(`{"type":"derp","tag":"svc","tls_id":99}`)
	if err := new(ServicesService).Save(db, "new", srv); err == nil {
		t.Error("accepted a missing service TLS reference")
	}
}
