package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestBotBindingCLIRequiresExplicitOwnerAndPreservesOutputOnReplay(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("SUI_DB_FOLDER", folder)
	if err := database.InitDB(config.GetDBPath()); err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.Client{Id: 7, Name: "synthetic-client", Group: "Exact Group"}).Error; err != nil {
		t.Fatal(err)
	}
	credential, err := botintegration.New(database.GetDB()).Issue(context.Background(), "", []string{"Exact Group"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(folder, "binding.json")
	args := []string{"-integration", credential.IntegrationID, "-customer", "customer-one", "-client-id", "7", "-kind", "paid", "-output", output}
	if err := botBinding(args); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var receipt botintegration.BindingReceipt
	if err := json.Unmarshal(before, &receipt); err != nil || receipt.ID == "" || *receipt.ClientID != 7 {
		t.Fatal("private binding receipt incomplete")
	}
	if err := botBinding(args); err == nil {
		t.Fatal("existing output file accepted")
	}
	after, err := os.ReadFile(output)
	if err != nil || string(before) != string(after) {
		t.Fatal("existing receipt was changed")
	}
	args[len(args)-1] = filepath.Join(folder, "replayed.json")
	if err := botBinding(args); err != nil {
		t.Fatal(err)
	}
	replayed, err := os.ReadFile(args[len(args)-1])
	if err != nil || string(replayed) != string(before) {
		t.Fatal("identical enrollment did not recover its committed receipt")
	}
	if err := botBinding([]string{"-integration", credential.IntegrationID, "-revoke", receipt.ID, "-output", filepath.Join(folder, "revoked.json")}); err != nil {
		t.Fatal(err)
	}
	args[len(args)-1] = filepath.Join(folder, "reenrollment.json")
	if err := botBinding(args); err == nil {
		t.Fatal("revoked binding was silently reactivated")
	}
}

func TestBotBindingCLIRejectsAmbiguousArgumentsBeforeCreatingStorage(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("SUI_DB_FOLDER", folder)
	for _, args := range [][]string{
		{}, {"-integration", "bi_example", "-output", "unused"},
		{"-integration", "bi_example", "-customer", "customer-one", "-client-id", "7", "-kind", "unknown", "-output", "unused"},
		{"-integration", "bi_example", "-revoke", "bs_example", "-customer", "customer-one", "-output", "unused"},
		{"-integration", "bi_example", "-revoke", "bs_example", "-client-id", "7", "-output", "unused"},
		{"-integration", "bi_example", "-revoke", "bs_example", "-kind", "paid", "-output", "unused"},
		{"-integration", "bi_example", "-revoke", "bs_example", "-output", "unused", "extra"},
		{"-client-id", "-1"},
	} {
		if err := botBinding(args); err == nil {
			t.Fatal("ambiguous binding arguments accepted")
		}
	}
	entries, err := os.ReadDir(folder)
	if err != nil || len(entries) != 0 {
		t.Fatal("invalid arguments initialized storage")
	}
}

func TestBindingOutputFailureDoesNotRunActionOrLeaveMisleadingReceipt(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "receipt.json")
	expected := []byte("original receipt")
	if err := os.WriteFile(path, expected, 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	action := func() (botintegration.BindingReceipt, error) {
		called = true
		return botintegration.BindingReceipt{}, bindingDeliveryError()
	}
	if err := deliverBindingReceipt(path, action); err == nil || called {
		t.Fatal("existing receipt allowed the binding action")
	}
	failed := filepath.Join(folder, "failed.json")
	if err := deliverBindingReceipt(failed, action); err == nil || !called {
		t.Fatal("failed binding accepted")
	}
	if _, err := os.Stat(failed); !os.IsNotExist(err) {
		t.Fatal("failed binding left a misleading output receipt")
	}
}
