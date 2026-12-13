package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestBotIntegrationCLIRequiresANewPrivateOutputAndPreservesLegacyTokens(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("SUI_DB_FOLDER", folder)
	if err := database.InitDB(config.GetDBPath()); err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.Client{Name: "synthetic-client", Group: "Exact Group"}).Error; err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(folder, "credential.json")
	if err := botIntegration([]string{"-group", "Exact Group", "-output", output}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var issued botintegration.IssuedCredential
	if err := json.Unmarshal(data, &issued); err != nil || issued.Token == "" || issued.IntegrationID == "" {
		t.Fatal("private credential output incomplete")
	}
	if err := botIntegration([]string{"-group", "Exact Group", "-output", output}); err == nil {
		t.Fatal("credential output was overwritten")
	}
	if err := botIntegration([]string{"-group", "missing", "-output", filepath.Join(folder, "failed.json")}); err == nil {
		t.Fatal("nonexistent group enrolled")
	}
	if _, err := os.Stat(filepath.Join(folder, "failed.json")); !os.IsNotExist(err) {
		t.Fatal("failed enrollment left a misleading credential file")
	}
	var count int64
	if err := database.GetDB().Model(&model.Tokens{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("integration created an administrator token")
	}
}
