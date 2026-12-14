package botintegration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
)

func TestOwnerSubscriptionReadsExposeOnlyBoundSafeDataAndAuthoritativeLinks(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	request.Label = "Public subscription"
	bound := bind(t, service, request)
	if err := db.Model(&model.Client{}).Where("id = ?", 1).Updates(map[string]any{"enable": true, "expiry": 200, "up": 9, "down": 4, "volume": 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Setting{Key: "subURI", Value: "https://sub.example.test/sub/"}).Error; err != nil {
		t.Fatal(err)
	}
	var before model.Client
	if err := db.First(&before, 1).Error; err != nil {
		t.Fatal(err)
	}
	page, err := service.Subscriptions(context.Background(), credential.Token, request.CustomerRef, 20, "")
	if err != nil || len(page.Items) != 1 || page.NextCursor != nil || page.Items[0].ID != bound.ID || page.Items[0].DisplayName != request.Label ||
		page.Items[0].AccessState != "active" || page.Items[0].Revision != 2 {
		t.Fatal("owner list lost binding, native state or revision")
	}
	encoded, _ := json.Marshal(page)
	for _, private := range []string{"synthetic-client", "synthetic-client-secret", "unrelated description", "sub.example.test", "links", "native_client_id"} {
		if bytes.Contains(encoded, []byte(private)) {
			t.Fatal("list exposed native credentials, description or owner links")
		}
	}
	value, err := service.Subscription(context.Background(), credential.Token, request.CustomerRef, bound.ID)
	if err != nil || value.ID != bound.ID || value.Revision != 2 || value.Links.Ordinary == nil || *value.Links.Ordinary != "https://sub.example.test/sub/synthetic-client" ||
		*value.Links.Clash != "https://sub.example.test/sub/synthetic-client?format=clash" || value.Usage.Availability != "stale" || value.Usage.MeasuredAt != nil {
		t.Fatal("owner detail did not reflect the native public prefix and actual samples")
	}
	caps, err := service.Capabilities(context.Background(), credential.Token)
	if err != nil || !reflect.DeepEqual(caps.SupportedReads, []string{"access_profiles.list", "access_profiles.get", "subscriptions.list", "subscriptions.get"}) ||
		!reflect.DeepEqual(caps.LinkFormats, []string{"ordinary", "clash", "happ"}) || len(caps.Commands) != 0 {
		t.Fatal("capabilities differ from the implemented reads and configured formats")
	}
	var after model.Client
	if err := db.First(&after, 1).Error; err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("read modified native client settings, counters or credentials")
	}
}

func TestOwnerReadsRejectCrossOwnerIntegrationRevocationAndNativeIDReuse(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	bound := bind(t, service, request)
	other := issue(t, service, "alpha", "beta")
	for _, candidate := range []struct{ token, owner, id string }{
		{credential.Token, "customer-two", bound.ID}, {other.Token, request.CustomerRef, bound.ID},
		{credential.Token, request.CustomerRef, "bs_missing"},
	} {
		if _, err := service.Subscription(context.Background(), candidate.token, candidate.owner, candidate.id); !errors.Is(err, ErrUnavailable) {
			t.Fatal("unknown and inaccessible owner details were distinguishable")
		}
		page, err := service.Subscriptions(context.Background(), candidate.token, candidate.owner, 20, "")
		if err != nil || (candidate.id != "bs_missing" && len(page.Items) != 0) {
			t.Fatal("foreign owner or integration received a bound subscription")
		}
	}
	if _, err := service.RevokeBinding(context.Background(), request.IntegrationID, bound.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Subscription(context.Background(), credential.Token, request.CustomerRef, bound.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatal("revoked binding exposed a detail")
	}
	if err := db.Delete(&model.Client{}, 1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Client{Id: 1, Name: "new-secret", Group: "alpha"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Subscription(context.Background(), credential.Token, request.CustomerRef, bound.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatal("old owner received a reused native client's secret")
	}
}

func TestOwnerPaginationIsBoundToOwnerCredentialIntegrationAndResource(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	first := bind(t, service, request)
	request.ClientID, request.Kind = 2, "trial"
	service.now = func() time.Time { return time.Unix(110, 0) }
	second := bind(t, service, request)
	page, err := service.Subscriptions(context.Background(), credential.Token, request.CustomerRef, 1, "")
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != second.ID || page.NextCursor == nil {
		t.Fatal("newest subscription did not precede the older binding")
	}
	last, err := service.Subscriptions(context.Background(), credential.Token, request.CustomerRef, 1, *page.NextCursor)
	if err != nil || len(last.Items) != 1 || last.Items[0].ID != first.ID || last.NextCursor != nil {
		t.Fatal("owner pagination lost or repeated a subscription")
	}
	rotated, err := service.Issue(context.Background(), request.IntegrationID, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	other := issue(t, service, "alpha", "beta")
	for _, candidate := range []struct{ token, owner string }{
		{credential.Token, "customer-two"}, {rotated.Token, request.CustomerRef}, {other.Token, request.CustomerRef},
	} {
		if _, err := service.Subscriptions(context.Background(), candidate.token, candidate.owner, 1, *page.NextCursor); !errors.Is(err, ErrInput) {
			t.Fatal("cursor crossed its owner, credential or integration boundary")
		}
	}
	groups, err := service.Profiles(context.Background(), credential.Token, 1, "")
	if err != nil || groups.NextCursor == nil {
		t.Fatal("group cursor fixture failed")
	}
	if _, err := service.Subscriptions(context.Background(), credential.Token, request.CustomerRef, 1, *groups.NextCursor); !errors.Is(err, ErrInput) {
		t.Fatal("group cursor entered the owner directory")
	}
	if _, err := service.Profiles(context.Background(), credential.Token, 1, *page.NextCursor); !errors.Is(err, ErrInput) {
		t.Fatal("owner cursor entered the group directory")
	}
	if err := db.Exec("DELETE FROM bot_integration_groups WHERE integration_id=?", request.IntegrationID).Error; err != nil {
		t.Fatal(err)
	}
	page, err = service.Subscriptions(context.Background(), credential.Token, request.CustomerRef, 20, "")
	if err != nil || len(page.Items) != 0 {
		t.Fatal("a previously enrolled owner retained access after grant removal")
	}
}

func TestOwnerReadConfigurationAndNativeProfileAreRefreshed(t *testing.T) {
	service, db, credential, request := bindingFixture(t)
	bound := bind(t, service, request)
	for _, uri := range []string{"", "http://sub.example.test/sub/", "https://sub.example.test/sub/"} {
		if err := db.Exec("DELETE FROM settings WHERE key='subURI'").Error; err != nil {
			t.Fatal(err)
		}
		if uri != "" {
			if err := db.Create(&model.Setting{Key: "subURI", Value: uri}).Error; err != nil {
				t.Fatal(err)
			}
		}
		value, err := service.Subscription(context.Background(), credential.Token, request.CustomerRef, bound.ID)
		if err != nil || (value.Links.Ordinary != nil) != (uri == "https://sub.example.test/sub/") {
			t.Fatal("public URI configuration was cached, guessed or ignored")
		}
	}
	if err := db.Create(&model.Setting{Key: "subURI", Value: "https://other.example.test/"}).Error; err != nil {
		t.Fatal(err)
	}
	value, err := service.Subscription(context.Background(), credential.Token, request.CustomerRef, bound.ID)
	if err != nil || value.Links.Ordinary != nil {
		t.Fatal("ambiguous native settings selected an arbitrary public URL")
	}
	if err := db.Model(&model.Client{}).Where("id=?", 1).Update("group", "beta").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Subscription(context.Background(), credential.Token, request.CustomerRef, bound.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatal("out-of-band profile change was silently adopted")
	}
}

func TestOwnerReadsRecheckRevokedAndRotatedCredentialsAndInvalidInputs(t *testing.T) {
	service, _, credential, request := bindingFixture(t)
	bound := bind(t, service, request)
	rotated, err := service.Issue(context.Background(), request.IntegrationID, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RevokeCredential(context.Background(), request.IntegrationID, credential.CredentialID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Subscription(context.Background(), credential.Token, request.CustomerRef, bound.ID); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked credential retained detail access")
	}
	if _, err := service.Subscriptions(context.Background(), credential.Token, request.CustomerRef, 20, ""); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked credential retained directory access")
	}
	if _, err := service.Subscription(context.Background(), rotated.Token, request.CustomerRef, bound.ID); err != nil {
		t.Fatal("rotation lost the integration's existing owner namespace")
	}
	for _, owner := range []string{"", "../owner", "owner/other"} {
		if _, err := service.Subscriptions(context.Background(), rotated.Token, owner, 20, ""); !errors.Is(err, ErrInput) {
			t.Fatal("invalid owner reference accepted")
		}
	}
	for _, limit := range []int{0, 101} {
		if _, err := service.Subscriptions(context.Background(), rotated.Token, request.CustomerRef, limit, ""); !errors.Is(err, ErrInput) {
			t.Fatal("unbounded page accepted")
		}
	}
	if _, err := service.Subscription(context.Background(), rotated.Token, request.CustomerRef, "../id"); !errors.Is(err, ErrInput) {
		t.Fatal("invalid subscription reference accepted")
	}
	if err := service.Revoke(context.Background(), request.IntegrationID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Subscription(context.Background(), rotated.Token, request.CustomerRef, bound.ID); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked integration retained detail access")
	}
}
