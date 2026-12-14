package botintegration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
)

func TestBindingNativeGuardsPreventTakeoverReplacementAndHistoryErasure(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	value := bind(t, service, request)
	statements := []string{
		`UPDATE bot_subscription_bindings SET customer_ref='customer-two'`,
		`UPDATE bot_subscription_bindings SET integration_id='bi_other'`,
		`UPDATE bot_subscription_bindings SET profile_id='bg_other'`,
		`UPDATE bot_subscription_bindings SET kind='trial'`,
		`UPDATE bot_subscription_bindings SET created_at=101`,
		`UPDATE bot_subscription_bindings SET client_id=2`,
		`UPDATE bot_subscription_bindings SET client_id=NULL, retired_at=101`,
		`UPDATE bot_subscription_bindings SET retired_at=101`,
		`UPDATE bot_subscription_bindings SET revoked_at=99`,
		`DELETE FROM bot_subscription_bindings`,
		`UPDATE clients SET id=3 WHERE id=1`,
		`INSERT OR REPLACE INTO clients(id,name,"group") VALUES(1,'replacement','alpha')`,
		`REPLACE INTO clients(id,name,"group") VALUES(1,'replacement','alpha')`,
	}
	for _, statement := range statements {
		if err := db.Exec(statement).Error; err == nil {
			t.Fatalf("native identity guard accepted %s", statement)
		}
		found, err := service.Binding(context.Background(), credential.Token, request.CustomerRef, value.ID)
		if err != nil || found.ID != value.ID || *found.ClientID != 1 {
			t.Fatal("rejected mutation damaged the binding")
		}
	}
	if _, err := service.RevokeBinding(context.Background(), request.IntegrationID, value.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE bot_subscription_bindings SET revoked_at=NULL").Error; err == nil {
		t.Fatal("native revocation was reversible")
	}
	if err := db.Delete(&model.Client{}, 1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE bot_subscription_bindings SET client_id=2, retired_at=NULL").Error; err == nil {
		t.Fatal("retired binding was reattached to another client")
	}
}

func TestBindingNativeInsertRequiresExistingClientIntegrationAndCurrentExactGrant(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	other := issue(t, service, "beta")
	profiles, err := service.Profiles(context.Background(), credential.Token, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	alpha, beta := profiles.Items[0].ID, profiles.Items[1].ID
	for _, test := range []struct {
		integration, profile string
		client               uint
	}{
		{credential.IntegrationID, "bg_unknown", 1},
		{other.IntegrationID, "bg_unknown", 1},
		{credential.IntegrationID, "bg_unknown", 99},
		{other.IntegrationID, alpha, 1},
		{credential.IntegrationID, beta, 1},
		{credential.IntegrationID, alpha, 99},
	} {
		row := model.BotSubscriptionBinding{ID: "bs_invalid", IntegrationID: test.integration, CustomerRef: request.CustomerRef,
			ProfileID: test.profile, ClientID: &test.client, Kind: "paid", CreatedAt: 100}
		if err := db.Create(&row).Error; err == nil {
			t.Fatal("inconsistent native binding was inserted")
		}
	}
	value := bind(t, service, request)
	if err := db.Exec("DELETE FROM bot_integration_groups WHERE integration_id = ? AND profile_id = ?", credential.IntegrationID, value.ProfileID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Binding(context.Background(), credential.Token, request.CustomerRef, value.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatal("removed exact group grant still authorized the binding")
	}
	if _, err := service.RevokeBinding(context.Background(), request.IntegrationID, value.ID); err != nil {
		t.Fatal("operator could not revoke after group grant removal")
	}
}

func TestBindingEnrollmentRejectsMissingUngrantableAndInvalidRequests(t *testing.T) {
	service, _, _, request := bindingFixture(t)
	for _, edit := range []func(*BindRequest){
		func(r *BindRequest) { r.CustomerRef = "" },
		func(r *BindRequest) { r.CustomerRef = "../customer" },
		func(r *BindRequest) { r.IntegrationID = "" },
		func(r *BindRequest) { r.Kind = "unknown" },
		func(r *BindRequest) { r.ClientID = 0 },
	} {
		changed := request
		edit(&changed)
		if _, err := service.Bind(context.Background(), changed); !errors.Is(err, ErrInput) {
			t.Fatal("invalid binding request accepted")
		}
	}
	request.ClientID = 99
	if _, err := service.Bind(context.Background(), request); !errors.Is(err, ErrUnavailable) {
		t.Fatal("nonexistent native client enrolled")
	}
	request.ClientID = 1
	other := issue(t, service, "beta")
	request.IntegrationID = other.IntegrationID
	if _, err := service.Bind(context.Background(), request); !errors.Is(err, ErrUnavailable) {
		t.Fatal("ungranted native client enrolled")
	}
	service.now = func() time.Time { return time.Unix(0, 0) }
	if _, err := service.Bind(context.Background(), request); !errors.Is(err, ErrInput) {
		t.Fatal("invalid binding clock accepted")
	}
}

func TestBindingChecksRevokedRotatedExpiredIntegrationCredentials(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	value := bind(t, service, request)
	rotated, err := service.Issue(context.Background(), credential.IntegrationID, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RevokeCredential(context.Background(), credential.IntegrationID, credential.CredentialID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Binding(context.Background(), credential.Token, request.CustomerRef, value.ID); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked credential retained binding access")
	}
	if _, err := service.Binding(context.Background(), rotated.Token, request.CustomerRef, value.ID); err != nil {
		t.Fatal("rotation lost the integration binding namespace")
	}
	if err := db.Model(&model.BotIntegration{}).Where("id = ?", request.IntegrationID).Update("expires_at", 100).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Binding(context.Background(), rotated.Token, request.CustomerRef, value.ID); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("expired integration retained binding access")
	}
	if _, err := service.Bind(context.Background(), request); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("expired integration accepted enrollment")
	}
	if _, err := service.RevokeBinding(context.Background(), request.IntegrationID, value.ID); err != nil {
		t.Fatal("operator could not revoke an expired integration binding")
	}
}

func TestBindingEnrollmentRollbackDoesNotLeavePartialIdentity(t *testing.T) {
	service, db, _, request := bindingFixture(t)
	if err := db.Exec(`CREATE TRIGGER reject_binding AFTER INSERT ON bot_subscription_bindings
	  BEGIN SELECT RAISE(ABORT, 'injected binding failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if value, err := service.Bind(context.Background(), request); err == nil || value.ID != "" {
		t.Fatal("failed binding returned an accepted identity")
	}
	var count int64
	if err := db.Model(&model.BotSubscriptionBinding{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("failed binding left a partial identity")
	}
	if err := db.Exec("DROP TRIGGER reject_binding").Error; err != nil {
		t.Fatal(err)
	}
	bind(t, service, request)
}
