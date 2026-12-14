package database

import (
	"context"
	"testing"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
)

func TestNativeBackupPreservesRevisionAndContinuesItsGuards(t *testing.T) {
	store, credential, client := earlierBindingFixture(t)
	if err := initializeSchema(store); err != nil {
		t.Fatal(err)
	}
	if err := store.Model(&model.Client{}).Where("id=?", client.Id).Update("expiry", 300).Error; err != nil {
		t.Fatal(err)
	}
	contents, err := GetDb("")
	if err != nil {
		t.Fatal(err)
	}
	restored := openBackup(t, contents)
	service := botintegration.New(restored)
	value, err := service.Subscription(context.Background(), credential.Token, "customer-one", "bs_earlier")
	if err != nil || value.Revision != 2 {
		t.Fatal("native backup changed the current concurrency fence")
	}
	if err := restored.Model(&model.Client{}).Where("id=?", client.Id).Update("expiry", 400).Error; err != nil {
		t.Fatal(err)
	}
	value, err = service.Subscription(context.Background(), credential.Token, "customer-one", "bs_earlier")
	if err != nil || value.Revision != 3 {
		t.Fatal("native restore lost the desired-change revision trigger")
	}
	if err := restored.Model(&model.BotClientRevision{}).Where("subscription_id=?", "bs_earlier").Update("revision", 1).Error; err == nil {
		t.Fatal("native restore lost the irreversible revision guard")
	}
}

func TestNativeBackupRejectsIndependentExclusionOfOwnerRevisionDependencies(t *testing.T) {
	store, _, _ := earlierBindingFixture(t)
	if err := initializeSchema(store); err != nil {
		t.Fatal(err)
	}
	for _, exclude := range []string{"bot_client_revisions", "bot_subscription_bindings", "clients"} {
		if contents, err := GetDb(exclude); err == nil || contents != nil {
			t.Fatal("partial owner-history exclusion produced an apparently usable backup")
		}
	}
}
