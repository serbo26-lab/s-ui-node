package botintegration

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func integrationFixture(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "integration.sqlite")
	db, err := gorm.Open(sqlite.Open(path+"?_journal_mode=WAL&_busy_timeout=10000&_txlock=immediate"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&model.BotPanelIdentity{}, &model.BotIntegration{}, &model.BotCredential{}, &model.BotCredentialCommand{}, &model.BotGroupProfile{}, &model.BotIntegrationGroup{}, &model.Client{}, &model.Node{}, &model.NodeGroup{}, &model.Setting{}, &ipmodel.Settings{}, &ipmodel.GroupRule{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.Client{Id: 1, Name: "synthetic-client", Group: "alpha", Desc: "unrelated description", Config: json.RawMessage(`{"secret":"synthetic-client-secret"}`)},
		&model.Client{Id: 2, Name: "local-client", Group: "beta", Config: json.RawMessage(`{}`)},
		&model.Node{Id: 1, Name: "first", Enable: true, Address: "https://node.example.test", Config: json.RawMessage(`{}`)},
		&model.Node{Id: 2, Name: "second", Enable: false, Config: json.RawMessage(`{}`)},
		&model.NodeGroup{NodeId: 1, Group: "alpha"}, &model.NodeGroup{NodeId: 2, Group: "alpha"},
		&ipmodel.Settings{ID: 1, Enabled: true, DefaultLimit: 5},
		&ipmodel.GroupRule{Group: "alpha", Limit: 0},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	service := New(db)
	service.now = func() time.Time { return time.Unix(100, 0) }
	return service, db
}

func issue(t *testing.T, service *Service, names ...string) IssuedCredential {
	t.Helper()
	value, err := service.Issue(context.Background(), "", names, 0)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestExplicitEnrollmentAndSafeGroupReadsPreserveNativeConfiguration(t *testing.T) {
	service, db := integrationFixture(t)
	var before []model.Client
	if err := db.Order("id").Find(&before).Error; err != nil {
		t.Fatal(err)
	}
	credential := issue(t, service, "alpha", "beta")
	if !tokenPattern.MatchString(credential.Token) || credential.CredentialID != digest(credential.Token) {
		t.Fatal("credential format or reference is incorrect")
	}
	var stored model.BotCredential
	if err := db.First(&stored, "digest = ?", credential.CredentialID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Digest == credential.Token {
		t.Fatal("raw credential was stored")
	}
	capabilities, err := service.Capabilities(context.Background(), credential.Token)
	if err != nil || capabilities.PanelID != credential.PanelID || len(capabilities.Commands) != 0 || len(capabilities.SupportedReads) != 4 {
		t.Fatalf("invalid capabilities: %v", err)
	}
	page, err := service.Profiles(context.Background(), credential.Token, 1, "")
	if err != nil || len(page.Items) != 1 || page.NextCursor == nil {
		t.Fatalf("first page: %v", err)
	}
	alpha := page.Items[0]
	if alpha.Name != "alpha" || *alpha.Locations.Count != 2 || alpha.IPLimit.Mode != "unlimited" || alpha.IPLimit.Limit != nil || alpha.Revision != 1 {
		t.Fatalf("group facts differ: %+v", alpha)
	}
	second, err := service.Profiles(context.Background(), credential.Token, 1, *page.NextCursor)
	if err != nil || len(second.Items) != 1 || second.NextCursor != nil {
		t.Fatalf("second page: %v", err)
	}
	beta := second.Items[0]
	if beta.Name != "beta" || *beta.Locations.Count != 0 || *beta.IPLimit.Limit != 5 {
		t.Fatal("local-only or inherited policy was guessed")
	}
	assertSafeGroupPage(t, page, credential.Token)
	var after []model.Client
	if err := db.Order("id").Find(&after).Error; err != nil {
		t.Fatal(err)
	}
	left, _ := json.Marshal(before)
	right, _ := json.Marshal(after)
	if string(left) != string(right) {
		t.Fatal("read changed native clients")
	}
}

func assertSafeGroupPage(t *testing.T, page Page, token string) {
	t.Helper()
	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{token, "synthetic-client-secret", "node.example.test", "synthetic-client", "unrelated description"} {
		if strings.Contains(string(encoded), private) {
			t.Fatal("private native data entered group projection")
		}
	}
}

func TestGroupReferencesAreStableAndOtherIntegrationsRemainIsolated(t *testing.T) {
	service, _ := integrationFixture(t)
	alpha := issue(t, service, "alpha", "beta")
	beta := issue(t, service, "beta")
	again := issue(t, service, "alpha")
	first, _ := service.Profiles(context.Background(), alpha.Token, 1, "")
	repeated, _ := service.Profiles(context.Background(), again.Token, 20, "")
	if first.Items[0].ID != repeated.Items[0].ID {
		t.Fatal("enrollment changed native group reference")
	}
	for _, id := range []string{first.Items[0].ID, "unknown-profile"} {
		if _, err := service.Profile(context.Background(), beta.Token, id); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("cross-scope detail differs from unknown: %v", err)
		}
	}
	if _, err := service.Profiles(context.Background(), beta.Token, 1, *first.NextCursor); err == nil {
		t.Fatal("invalid cross-integration cursor accepted")
	}
}

func TestChangedAssignmentsPolicyAndDisappearanceAdvanceDurableRevision(t *testing.T) {
	service, db := integrationFixture(t)
	credential := issue(t, service, "alpha")
	page, err := service.Profiles(context.Background(), credential.Token, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	initial := page.Items[0]
	if err := db.Model(&ipmodel.GroupRule{}).Where("`group` = ?", "alpha").Update("limit", 3).Error; err != nil {
		t.Fatal(err)
	}
	current, err := service.Profile(context.Background(), credential.Token, initial.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Revision != 2 || *current.IPLimit.Limit != 3 {
		t.Fatal("changed policy not projected")
	}
	if err := db.Model(&ipmodel.Settings{}).Where("id = ?", 1).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	current, err = service.Profile(context.Background(), credential.Token, initial.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Revision != 3 || current.IPLimit.Mode != "unlimited" {
		t.Fatal("global enforcement disabled was not honored")
	}
	if err := db.Delete(&ipmodel.Settings{}, 1).Error; err != nil {
		t.Fatal(err)
	}
	current, err = service.Profile(context.Background(), credential.Token, initial.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Revision != 4 || current.IPLimit.Mode != "unavailable" {
		t.Fatal("missing policy was guessed")
	}
	if err := db.Delete(&model.Node{}, 2).Error; err != nil {
		t.Fatal(err)
	}
	current, err = service.Profile(context.Background(), credential.Token, initial.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Revision != 5 || *current.Locations.Count != 1 {
		t.Fatal("missing node was counted")
	}
	for _, row := range []any{&model.NodeGroup{}, &ipmodel.GroupRule{}, &model.Client{}} {
		if err := db.Where("`group` = ?", "alpha").Delete(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	reconstructed := New(db)
	reconstructed.now = service.now
	current, err = reconstructed.Profile(context.Background(), credential.Token, initial.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Enabled || current.Revision != 6 {
		t.Fatal("disappeared native selection remained eligible")
	}
}

func TestRotatedRevokedAndExpiredCredentialsAreCheckedOnEveryRequest(t *testing.T) {
	service, db := integrationFixture(t)
	original := issue(t, service, "alpha")
	rotated, err := service.Issue(context.Background(), original.IntegrationID, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if rotated.Token == original.Token || rotated.IntegrationID != original.IntegrationID || rotated.PanelID != original.PanelID {
		t.Fatal("rotation changed logical identity")
	}
	if err := service.RevokeCredential(context.Background(), original.IntegrationID, original.CredentialID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Capabilities(context.Background(), original.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked token accepted")
	}
	if _, err := service.Capabilities(context.Background(), rotated.Token); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.BotIntegration{}).Where("id = ?", original.IntegrationID).Update("expires_at", 100).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Capabilities(context.Background(), rotated.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("expiry boundary accepted")
	}
	if err := service.Revoke(context.Background(), original.IntegrationID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Issue(context.Background(), original.IntegrationID, nil, 0); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("disabled integration rotated")
	}
}

func TestInvalidEnrollmentAndFailedProjectionNeverLeavePartialRecords(t *testing.T) {
	service, db := integrationFixture(t)
	for _, groups := range [][]string{nil, {"missing"}, {"alpha", "alpha"}} {
		if _, err := service.Issue(context.Background(), "", groups, 0); err == nil {
			t.Fatal("invalid group enrollment succeeded")
		}
		var count int64
		if err := db.Model(&model.BotIntegration{}).Count(&count).Error; err != nil || count != 0 {
			t.Fatal("failed enrollment was partially committed")
		}
	}
	credential := issue(t, service, "alpha")
	page, err := service.Profiles(context.Background(), credential.Token, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	id := page.Items[0].ID
	if err := db.Exec("CREATE TRIGGER reject_projection BEFORE UPDATE ON bot_group_profiles BEGIN SELECT RAISE(ABORT,'synthetic projection failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&ipmodel.GroupRule{}).Where("`group` = ?", "alpha").Update("limit", 4).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Profile(context.Background(), credential.Token, id); err == nil {
		t.Fatal("partial projection returned as success")
	}
	var stored model.BotGroupProfile
	if err := db.First(&stored, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Revision != 1 {
		t.Fatal("projection revision committed after failure")
	}
}

func TestConcurrentReadProjectionHasOneRevisionForTheSameNewFacts(t *testing.T) {
	service, db := integrationFixture(t)
	credential := issue(t, service, "alpha")
	page, err := service.Profiles(context.Background(), credential.Token, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	id := page.Items[0].ID
	if err := db.Model(&ipmodel.GroupRule{}).Where("`group` = ?", "alpha").Update("limit", 4).Error; err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	results := make(chan Profile, 4)
	failures := make(chan error, 4)
	for range 4 {
		workers.Go(func() {
			value, err := service.Profile(context.Background(), credential.Token, id)
			results <- value
			failures <- err
		})
	}
	workers.Wait()
	close(results)
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	for value := range results {
		if value.Revision != 2 || *value.IPLimit.Limit != 4 {
			t.Fatal("concurrent read multiplied projection revision")
		}
	}
}
