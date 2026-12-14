package botintegration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/alireza0/s-ui/botintegration/storage"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func bindingFixture(t *testing.T) (*Service, *gorm.DB, IssuedCredential, BindRequest) {
	t.Helper()
	service, db := integrationFixture(t)
	if err := db.AutoMigrate(&model.BotSubscriptionBinding{}, &model.BotClientRevision{}, &model.BotAccessControl{}, &model.BotEntitlementOperation{}, &model.BotEntitlementAttempt{}, &model.BotEntitlementEffect{}, &model.BotAccessWork{}); err != nil {
		t.Fatal(err)
	}
	if err := storage.Initialize(db); err != nil {
		t.Fatal(err)
	}
	credential := issue(t, service, "alpha", "beta")
	return service, db, credential, BindRequest{IntegrationID: credential.IntegrationID, CustomerRef: "customer-one", ClientID: 1, Kind: "paid"}
}

func bind(t *testing.T, service *Service, request BindRequest) BindingReceipt {
	t.Helper()
	value, err := service.Bind(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestBindingEnrollmentIsExplicitStableAndDoesNotMutateNativeClient(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	var before model.Client
	if err := db.First(&before, 1).Error; err != nil {
		t.Fatal(err)
	}
	value := bind(t, service, request)
	replay := bind(t, service, request)
	if !reflect.DeepEqual(value, replay) || value.ID == "" || value.ProfileID == "" || *value.ClientID != 1 || value.CreatedAt != 100 {
		t.Fatal("identical enrollment did not preserve its complete receipt")
	}
	found, err := service.Binding(context.Background(), credential.Token, request.CustomerRef, value.ID)
	if err != nil || !reflect.DeepEqual(value, found) {
		t.Fatal("scoped binding lookup failed")
	}
	var after model.Client
	if err := db.First(&after, 1).Error; err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("binding changed native client identity, settings, counters or links")
	}
	encoded, _ := json.Marshal(value)
	for _, private := range []string{"synthetic-client-secret", "unrelated description", "synthetic-client"} {
		if bytes.Contains(encoded, []byte(private)) {
			t.Fatal("native private fields entered the receipt")
		}
	}
	caps, err := service.Capabilities(context.Background(), credential.Token)
	if err != nil || len(caps.SupportedReads) != 4 || len(caps.Commands) != 0 || len(caps.LinkFormats) != 0 {
		t.Fatal("implemented reads were absent, or commands/unconfigured URLs were advertised")
	}
}

func TestBindingOwnerAndIntegrationAreEnforcedBeforeNativeLookup(t *testing.T) {
	service, _, credential, request := bindingFixture(t)
	value := bind(t, service, request)
	other := issue(t, service, "alpha")
	for _, test := range []struct{ token, customer, id string }{
		{credential.Token, "customer-two", value.ID}, {other.Token, request.CustomerRef, value.ID},
		{credential.Token, request.CustomerRef, "bs_missing"},
	} {
		if _, err := service.Binding(context.Background(), test.token, test.customer, test.id); !errors.Is(err, ErrUnavailable) {
			t.Fatal("unknown and inaccessible bindings were distinguishable or exposed")
		}
	}
	if _, err := service.Binding(context.Background(), "invalid", request.CustomerRef, value.ID); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("invalid credential accepted")
	}
	if _, err := service.Binding(context.Background(), credential.Token, "../owner", value.ID); !errors.Is(err, ErrInput) {
		t.Fatal("invalid owner reference accepted")
	}
}

func TestBindingRejectsChangedOwnerKindAndOtherIntegration(t *testing.T) {
	service, _, _, request := bindingFixture(t)
	bind(t, service, request)
	other := issue(t, service, "alpha")
	for _, edit := range []func(*BindRequest){
		func(r *BindRequest) { r.CustomerRef = "customer-two" },
		func(r *BindRequest) { r.Kind = "trial" },
		func(r *BindRequest) { r.IntegrationID = other.IntegrationID },
	} {
		changed := request
		edit(&changed)
		if _, err := service.Bind(context.Background(), changed); !errors.Is(err, ErrBindingConflict) {
			t.Fatal("changed binding silently took over an existing native client")
		}
	}
}

func TestBindingNativeDeletionRetiresHistoryAndReusedClientIDHasNoOwner(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	value := bind(t, service, request)
	if err := db.Delete(&model.Client{}, 1).Error; err != nil {
		t.Fatal(err)
	}
	var historical model.BotSubscriptionBinding
	if err := db.First(&historical, "id = ?", value.ID).Error; err != nil || historical.ClientID != nil || historical.RetiredAt == nil || historical.CustomerRef != request.CustomerRef {
		t.Fatal("native deletion erased or preserved a live historical binding")
	}
	if err := db.Create(&model.Client{Id: 1, Name: "new-incarnation", Group: "alpha"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Binding(context.Background(), credential.Token, request.CustomerRef, value.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatal("old owner acquired the reused client ID")
	}
	request.CustomerRef = "customer-two"
	newBinding := bind(t, service, request)
	if newBinding.ID == value.ID {
		t.Fatal("a new native incarnation reused the old subscription reference")
	}
}

func TestBindingRevocationIsDurableIdempotentAndDoesNotDisableVPN(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	if err := db.Model(&model.Client{}).Where("id = ?", 1).Update("enable", true).Error; err != nil {
		t.Fatal(err)
	}
	value := bind(t, service, request)
	service.now = func() time.Time { return time.Unix(120, 0) }
	revoked, err := service.RevokeBinding(context.Background(), request.IntegrationID, value.ID)
	if err != nil || revoked.RevokedAt == nil || *revoked.RevokedAt != 120 {
		t.Fatal("revocation was not recorded")
	}
	service.now = func() time.Time { return time.Unix(140, 0) }
	repeated, err := service.RevokeBinding(context.Background(), request.IntegrationID, value.ID)
	if err != nil || !reflect.DeepEqual(revoked, repeated) {
		t.Fatal("revocation replay changed its evidence")
	}
	if _, err := service.Binding(context.Background(), credential.Token, request.CustomerRef, value.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatal("revoked binding remained accessible")
	}
	if _, err := service.Bind(context.Background(), request); !errors.Is(err, ErrBindingConflict) {
		t.Fatal("identical enrollment reactivated a revoked binding")
	}
	var client model.Client
	if err := db.First(&client, 1).Error; err != nil || !client.Enable {
		t.Fatal("integration revocation changed VPN enablement")
	}
}

func TestBindingUsesCurrentExactGroupGrantsAndNativeIdentityNotDescriptions(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	value := bind(t, service, request)
	for _, change := range []map[string]any{{"desc": "another customer", "name": "renamed-client"}, {"volume": 1, "up": 9, "expiry": 1, "enable": false}} {
		if err := db.Model(&model.Client{}).Where("id = ?", 1).Updates(change).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := service.Binding(context.Background(), credential.Token, request.CustomerRef, value.ID); err != nil {
			t.Fatal("mutable native presentation or access state reassigned ownership")
		}
	}
	if err := db.Model(&model.Client{}).Where("id = ?", 1).Update("group", "beta").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Binding(context.Background(), credential.Token, request.CustomerRef, value.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatal("changed native technical profile was silently adopted")
	}
	if _, err := service.Bind(context.Background(), request); !errors.Is(err, ErrBindingConflict) {
		t.Fatal("replay silently changed enrolled technical profile")
	}
}

func TestBindingConcurrentIdenticalEnrollmentCreatesOneReference(t *testing.T) {
	service, db, _, request := bindingFixture(t)
	var group sync.WaitGroup
	results := make(chan BindingReceipt, 8)
	failures := make(chan error, 8)
	for range 8 {
		group.Go(func() {
			value, err := service.Bind(context.Background(), request)
			results <- value
			failures <- err
		})
	}
	group.Wait()
	close(results)
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	var expected string
	for value := range results {
		if expected != "" && value.ID != expected {
			t.Fatal("parallel enrollment created different subscription references")
		}
		expected = value.ID
	}
	var count int64
	if err := db.Model(&model.BotSubscriptionBinding{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("parallel enrollment inserted duplicate bindings")
	}
}

func TestBindingConcurrentDifferentOwnersCannotTakeOverOneClient(t *testing.T) {
	service, db, _, request := bindingFixture(t)
	var group sync.WaitGroup
	results := make(chan error, 2)
	for _, owner := range []string{"customer-one", "customer-two"} {
		changed := request
		changed.CustomerRef = owner
		group.Go(func() {
			_, err := service.Bind(context.Background(), changed)
			results <- err
		})
	}
	group.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrBindingConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	var count int64
	if err := db.Model(&model.BotSubscriptionBinding{}).Count(&count).Error; err != nil || count != 1 || successes != 1 || conflicts != 1 {
		t.Fatal("competing owners did not produce one binding and one explicit conflict")
	}
}
