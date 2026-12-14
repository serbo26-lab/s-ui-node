package database

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
)

func TestNativeBackupRetainsBindingHistoryAndDeletionGuards(t *testing.T) {
	if err := InitDB(filepath.Join(t.TempDir(), "bindings.db")); err != nil {
		t.Fatal(err)
	}
	for _, client := range []model.Client{
		{Id: 1, Name: "active-client", Group: "exact-group", Config: json.RawMessage(`{}`)},
		{Id: 2, Name: "revoked-client", Group: "exact-group", Config: json.RawMessage(`{}`)},
		{Id: 3, Name: "retired-client", Group: "exact-group", Config: json.RawMessage(`{}`)},
	} {
		if err := db.Create(&client).Error; err != nil {
			t.Fatal(err)
		}
	}
	service := botintegration.New(db)
	credential, err := service.Issue(context.Background(), "", []string{"exact-group"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var history []botintegration.BindingReceipt
	for id := uint(1); id <= 3; id++ {
		value, err := service.Bind(context.Background(), botintegration.BindRequest{IntegrationID: credential.IntegrationID, CustomerRef: "customer-one", ClientID: id, Kind: "paid"})
		if err != nil {
			t.Fatal(err)
		}
		history = append(history, value)
	}
	if _, err := service.RevokeBinding(context.Background(), credential.IntegrationID, history[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&model.Client{}, 3).Error; err != nil {
		t.Fatal(err)
	}
	var before []model.BotSubscriptionBinding
	if err := db.Order("id").Find(&before).Error; err != nil {
		t.Fatal(err)
	}
	contents, err := GetDb("")
	if err != nil {
		t.Fatal(err)
	}
	restored := openBackup(t, contents)
	var after []model.BotSubscriptionBinding
	if err := restored.Order("id").Find(&after).Error; err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("native backup changed binding identities, owners or revocation history")
	}
	restoredService := botintegration.New(restored)
	if _, err := restoredService.Binding(context.Background(), credential.Token, "customer-one", history[0].ID); err != nil {
		t.Fatal("restored active binding is inaccessible")
	}
	for _, value := range history[1:] {
		if _, err := restoredService.Binding(context.Background(), credential.Token, "customer-one", value.ID); !errors.Is(err, botintegration.ErrUnavailable) {
			t.Fatal("restore reactivated revoked or retired binding")
		}
	}
	if err := restored.Delete(&model.Client{}, 1).Error; err != nil {
		t.Fatal(err)
	}
	if err := restored.Create(&model.Client{Id: 1, Name: "new-incarnation", Group: "exact-group"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := restoredService.Binding(context.Background(), credential.Token, "customer-one", history[0].ID); !errors.Is(err, botintegration.ErrUnavailable) {
		t.Fatal("restored deletion guard allowed ownership of a reused native ID")
	}
}

func TestNativeBackupPreservesHistoricalBindingAfterGroupGrantRevocation(t *testing.T) {
	if err := InitDB(filepath.Join(t.TempDir(), "revoked-grant.db")); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Client{Id: 1, Name: "synthetic-client", Group: "exact-group"}).Error; err != nil {
		t.Fatal(err)
	}
	service := botintegration.New(db)
	credential, err := service.Issue(context.Background(), "", []string{"exact-group"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	value, err := service.Bind(context.Background(), botintegration.BindRequest{IntegrationID: credential.IntegrationID, CustomerRef: "customer-one", ClientID: 1, Kind: "trial"})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Revoke(context.Background(), credential.IntegrationID); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM bot_integration_groups WHERE integration_id = ?", credential.IntegrationID).Error; err != nil {
		t.Fatal(err)
	}
	contents, err := GetDb("")
	if err != nil {
		t.Fatal(err)
	}
	restored := openBackup(t, contents)
	var binding model.BotSubscriptionBinding
	if err := restored.First(&binding, "id = ?", value.ID).Error; err != nil || binding.Kind != "trial" {
		t.Fatal("backup discarded historical ownership after revocation")
	}
	if err := restored.Delete(&model.BotSubscriptionBinding{}, "id = ?", value.ID).Error; err == nil {
		t.Fatal("backup lost immutable history guard")
	}
}
