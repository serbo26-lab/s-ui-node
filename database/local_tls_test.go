package database

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestOptionalTLSReference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "local.db")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(InitDB(path))
	db := GetDB()
	closeDB := func() { sql, err := db.DB(); check(err); check(sql.Close()) }
	defer func() { closeDB() }()
	in := model.Inbound{Type: "vless", Tag: "one", Options: json.RawMessage("{}")}
	srv := model.Service{Type: "derp", Tag: "two", Options: json.RawMessage("{}")}
	check(db.Create(&in).Error)
	check(db.Create(&srv).Error)
	checkRefs := func(step string) {
		t.Helper()
		var count int64
		check(db.Raw("SELECT count(*) FROM pragma_foreign_key_check").Scan(&count).Error)
		if count != 0 {
			t.Errorf("%s: %d broken links", step, count)
		}
		for _, table := range []string{"inbounds", "services"} {
			check(db.Table(table).Where("tls_id IS NULL").Count(&count).Error)
			if count != 1 {
				t.Errorf("%s: missing optional TLS value in %s", step, table)
			}
		}
	}
	checkRefs("create")
	check(db.Create(&model.Tls{Id: 9, Name: "test", Server: json.RawMessage("{}"), Client: json.RawMessage("{}")}).Error)
	in.TlsId, srv.TlsId = 9, 9
	check(db.Save(&in).Error)
	check(db.Save(&srv).Error)
	var saved model.Inbound
	var service model.Service
	check(db.Preload("Tls").First(&saved, in.Id).Error)
	check(db.Preload("Tls").First(&service, srv.Id).Error)
	if saved.Tls == nil || service.Tls == nil || saved.Tls.Id != 9 || service.Tls.Id != 9 {
		t.Fatal("TLS not loaded")
	}
	in.TlsId, srv.TlsId = 0, 0
	check(db.Save(&in).Error)
	check(db.Save(&srv).Error)
	checkRefs("remove")
	check(db.Exec("UPDATE inbounds SET tls_id=0").Error)
	check(db.Exec("UPDATE services SET tls_id=0").Error)
	closeDB()
	check(InitDB(path))
	db = GetDB()
	checkRefs("reopen")
	var restored model.Inbound
	check(db.First(&restored, in.Id).Error)
	full, err := restored.MarshalFull()
	check(err)
	data, err := json.Marshal(full)
	check(err)
	var wire map[string]any
	check(json.Unmarshal(data, &wire))
	if wire["tls_id"] != float64(0) {
		t.Error("absent TLS must still be zero on the wire")
	}
}
