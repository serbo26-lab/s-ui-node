package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/gin-gonic/gin"
)

type syntheticBotReads struct {
	calls   int
	failure error
}

func (service *syntheticBotReads) Capabilities(ctx context.Context, token string) (botintegration.Capabilities, error) {
	service.calls++
	return botintegration.Capabilities{ContractVersion: "1", PanelID: "panel-example", Commands: []string{}, LinkFormats: []string{}, MaxPageSize: 100, SupportedReads: []string{botintegration.ListGroups, botintegration.GetGroup}}, service.failure
}
func (service *syntheticBotReads) Profiles(ctx context.Context, token string, limit int, cursor string) (botintegration.Page, error) {
	service.calls++
	return botintegration.Page{Items: []botintegration.Profile{}}, service.failure
}
func (service *syntheticBotReads) Profile(ctx context.Context, token, id string) (botintegration.Profile, error) {
	service.calls++
	return botintegration.Profile{ID: id, Name: "Exact Group"}, service.failure
}
func (service *syntheticBotReads) Subscriptions(ctx context.Context, token, customer string, limit int, cursor string) (botintegration.SubscriptionPage, error) {
	service.calls++
	return botintegration.SubscriptionPage{Items: []botintegration.SubscriptionSummary{}}, service.failure
}
func (service *syntheticBotReads) Subscription(ctx context.Context, token, customer, id string) (botintegration.Subscription, error) {
	service.calls++
	return botintegration.Subscription{SubscriptionSummary: botintegration.SubscriptionSummary{ID: id, CustomerRef: customer}}, service.failure
}

func TestBotReadHandlerUsesDedicatedNamespaceAndStableJSONErrors(t *testing.T) {
	for _, candidate := range []struct {
		path    string
		failure error
		status  int
		code    string
	}{
		{"/capabilities", nil, 200, "supported_reads"},
		{"/access-profiles", nil, 200, "items"},
		{"/access-profiles/bg_example", botintegration.ErrUnavailable, 404, "resource_unavailable"},
		{"/capabilities", botintegration.ErrUnauthorized, 401, "integration_unauthorized"},
		{"/capabilities", errors.New("synthetic private database diagnostics"), 503, "integration_unavailable"},
	} {
		service := &syntheticBotReads{failure: candidate.failure}
		engine := gin.New()
		RegisterBotReads(engine.Group("/base/apiv2/bot/v1"), service)
		request := httptest.NewRequest(http.MethodGet, "/base/apiv2/bot/v1"+candidate.path, nil)
		request.Header.Set("Token", "synthetic-read-credential")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		if response.Code != candidate.status || !strings.Contains(response.Body.String(), candidate.code) {
			t.Fatalf("unexpected result %d: %s", response.Code, response.Body.String())
		}
		if response.Header().Get("Cache-Control") != "no-store" || !strings.Contains(response.Header().Get("Content-Type"), "application/json") {
			t.Fatal("response could be cached or mistaken for HTML")
		}
		if strings.Contains(response.Body.String(), "private database") {
			t.Fatal("underlying error escaped")
		}
	}
}

func TestBotReadHandlerRejectsAmbiguousQueryAndHeaderWithoutCallingService(t *testing.T) {
	for _, candidate := range []struct {
		path    string
		headers []string
		status  int
	}{
		{"/capabilities", nil, 401},
		{"/capabilities", []string{""}, 401},
		{"/capabilities", []string{"one", "two"}, 401},
		{"/capabilities?token=query", []string{"one"}, 400},
		{"/access-profiles?limit=0", []string{"one"}, 400},
		{"/access-profiles?limit=101", []string{"one"}, 400},
		{"/access-profiles?limit=x", []string{"one"}, 400},
		{"/access-profiles?limit=1&limit=2", []string{"one"}, 400},
		{"/access-profiles?cursor=", []string{"one"}, 400},
		{"/access-profiles?cursor=" + strings.Repeat("x", 2049), []string{"one"}, 400},
		{"/access-profiles?owner=another", []string{"one"}, 400},
		{"/access-profiles/id?owner=another", []string{"one"}, 400},
	} {
		service := &syntheticBotReads{}
		engine := gin.New()
		RegisterBotReads(engine.Group("/apiv2/bot/v1"), service)
		request := httptest.NewRequest(http.MethodGet, "/apiv2/bot/v1"+candidate.path, nil)
		for _, value := range candidate.headers {
			request.Header.Add("Token", value)
		}
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		if response.Code != candidate.status || service.calls != 0 {
			t.Fatalf("ambiguous input reached service: %d / %d", response.Code, service.calls)
		}
	}
}

func TestBotCredentialCannotAuthenticateAsAnAdministratorEvenIfInsertedInLegacyTokenCache(t *testing.T) {
	handler := &APIv2Handler{tokens: []TokenInMemory{{Token: "bti_" + strings.Repeat("A", 43), Username: "fixture-admin"}}}
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodGet, "/apiv2/status", nil)
	context.Request.Header.Set("Token", "bti_"+strings.Repeat("A", 43))
	if handler.findUsername(context) != "" {
		t.Fatal("integration credential became administrator authority")
	}
}

func TestUnsupportedBotReadIsJSONInsteadOfAPanelLoginOrSPA(t *testing.T) {
	engine := gin.New()
	engine.NoRoute(UnsupportedBotRead)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(method, "/apiv2/bot/v1/subscriptions", nil))
		if response.Code != http.StatusNotFound || !strings.Contains(response.Body.String(), "read_not_supported") || response.Header().Get("Location") != "" {
			t.Fatal("unsupported operation reached HTML or login fallback")
		}
	}
}

func TestBotAndAdministratorNamespacesRemainIsolatedWithRealSQLiteCredentials(t *testing.T) {
	_, administratorToken := apiv2TestServer(t)
	for _, row := range []any{
		&model.Client{Name: "synthetic-group-client", Group: "Exact Group"},
		&ipmodel.Settings{ID: 1, Enabled: false},
	} {
		if err := database.GetDB().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	service := botintegration.New(database.GetDB())
	credential, err := service.Issue(context.Background(), "", []string{"Exact Group"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	RegisterBotReads(engine.Group("/apiv2/bot/v1"), service)
	NewAPIv2Handler(engine.Group("/apiv2"))
	for _, candidate := range []struct {
		path, token, body string
		status            int
	}{
		{"/apiv2/bot/v1/capabilities", administratorToken, "integration_unauthorized", http.StatusUnauthorized},
		{"/apiv2/bot/v1/capabilities", credential.Token, credential.PanelID, http.StatusOK},
		{"/apiv2/bot/v1/access-profiles", credential.Token, "Exact Group", http.StatusOK},
		{"/apiv2/clients", credential.Token, `"success":false`, http.StatusOK},
	} {
		request := httptest.NewRequest(http.MethodGet, candidate.path, nil)
		request.Header.Set("Token", candidate.token)
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		if response.Code != candidate.status || !strings.Contains(response.Body.String(), candidate.body) {
			t.Fatalf("credential namespace boundary failed: %d / %s", response.Code, response.Body.String())
		}
	}
}
