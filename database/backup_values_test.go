package database

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestNativeBackupsPreserveExplicitFalseValues(t *testing.T) {
	nodeBackupFixture(t)
	requireNodeTestSuccess(t, db.Create(&model.Inbound{Id: 1, Type: "vless", Tag: "fixture-disabled", Options: json.RawMessage(`{"listen_port":24443}`)}).Error)
	requireNodeTestSuccess(t, db.Model(&model.Inbound{}).Where("id = ?", 1).Update("enable", false).Error)
	for _, format := range []string{"sqlite", "zip"} {
		t.Run(format, func(t *testing.T) {
			body, err := GetDb("")
			requireNodeTestSuccess(t, err)
			if format == "zip" {
				archive, err := GetFullBackup("")
				requireNodeTestSuccess(t, err)
				candidate := openNodeArchive(t, archive)
				var inbound model.Inbound
				requireNodeTestSuccess(t, candidate.First(&inbound, 1).Error)
				if inbound.Enable {
					t.Fatal("ZIP backup enabled a disabled inbound")
				}
				return
			}
			candidate := openBackup(t, body)
			var inbound model.Inbound
			requireNodeTestSuccess(t, candidate.First(&inbound, 1).Error)
			if inbound.Enable {
				t.Fatal("SQLite backup enabled a disabled inbound")
			}
			if !json.Valid(inbound.Options) {
				t.Fatal("backup changed JSON storage")
			}
		})
	}
}
