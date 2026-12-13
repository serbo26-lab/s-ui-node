package database

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
)

func TestNativeBackupRetainsIntegrationIdentityDigestsGrantsAndGroupRevision(t *testing.T) {
	if err := InitDB(filepath.Join(t.TempDir(), "integration.db")); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.Client{Name: "synthetic-client", Group: "exact-group", Config: json.RawMessage(`{}`)},
		&ipmodel.Settings{ID: 1, Enabled: true, DefaultLimit: 2},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	service := botintegration.New(db)
	credential, err := service.Issue(context.Background(), "", []string{"exact-group"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	before, err := service.Profiles(context.Background(), credential.Token, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	contents, err := GetDb("")
	if err != nil {
		t.Fatal(err)
	}
	restored := openBackup(t, contents)
	restoredService := botintegration.New(restored)
	capabilities, err := restoredService.Capabilities(context.Background(), credential.Token)
	if err != nil {
		t.Fatal(err)
	}
	if capabilities.PanelID != credential.PanelID {
		t.Fatal("backup changed panel identity")
	}
	after, err := restoredService.Profiles(context.Background(), credential.Token, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	left, _ := json.Marshal(before)
	right, _ := json.Marshal(after)
	if string(left) != string(right) {
		t.Fatal("backup changed group references or revision")
	}
}

func TestStockCompatibleBackupReportsOmittedBotIntegrationState(t *testing.T) {
	compatibilityFixture(t)
	row := model.BotIntegration{ID: "integration-example", Enabled: true}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	_, report := compatibleDownload(t, "")
	for _, omission := range report.Omitted {
		if omission.Table == "bot_integrations" && omission.Count == 1 {
			return
		}
	}
	t.Fatal("stock export silently omitted integration authorization")
}
