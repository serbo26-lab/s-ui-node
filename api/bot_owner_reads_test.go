package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/gin-gonic/gin"
)

type ownerReadHTTPCase struct {
	path, token, want string
	status            int
	private           bool
}

func TestOwnerReadHTTPUsesNativeSQLiteAndNeverAdministratorFallback(t *testing.T) {
	_, administratorToken := apiv2TestServer(t)
	if err := database.GetDB().Exec("DELETE FROM settings WHERE key='subURI'").Error; err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{
		&model.Client{Id: 77, Name: "synthetic-owner-secret", Group: "Exact Group", Enable: true,
			Config: json.RawMessage(`{"uuid":"synthetic-vpn-secret"}`), Desc: "synthetic private description"},
		&model.Setting{Key: "subURI", Value: "https://sub.example.test/base/"},
	} {
		if err := database.GetDB().Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	service := botintegration.New(database.GetDB())
	credential, err := service.Issue(context.Background(), "", []string{"Exact Group"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := service.Bind(context.Background(), botintegration.BindRequest{
		IntegrationID: credential.IntegrationID, CustomerRef: "customer-one", ClientID: 77, Kind: "paid", Label: "Public label",
	})
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	engine.NoRoute(UnsupportedBotRead)
	RegisterBotReads(engine.Group("/apiv2/bot/v1"), service)
	NewAPIv2Handler(engine.Group("/apiv2"))
	var unavailable string
	for _, test := range []ownerReadHTTPCase{
		{"/apiv2/bot/v1/customers/customer-one/subscriptions", credential.Token, "Public label", 200, false},
		{"/apiv2/bot/v1/subscriptions/" + bound.ID + "?customer_ref=customer-one", credential.Token, "https://sub.example.test/base/synthetic-owner-secret", 200, true},
		{"/apiv2/bot/v1/subscriptions/" + bound.ID + "?customer_ref=customer-two", credential.Token, "resource_unavailable", 404, false},
		{"/apiv2/bot/v1/subscriptions/bs_missing?customer_ref=customer-one", credential.Token, "resource_unavailable", 404, false},
		{"/apiv2/bot/v1/subscriptions/" + bound.ID + "?customer_ref=customer-one", administratorToken, "integration_unauthorized", 401, false},
		{"/apiv2/bot/v1/subscriptions/" + bound.ID, credential.Token, "invalid_request", 400, false},
		{"/apiv2/bot/v1/subscriptions/" + bound.ID + "?customer_ref=customer-one&customer_ref=customer-two", credential.Token, "invalid_request", 400, false},
		{"/apiv2/bot/v1/customers/customer-one/subscriptions?limit=1&limit=2", credential.Token, "invalid_request", 400, false},
		{"/apiv2/bot/v1/customers/customer-one/subscriptions?limit=%zz", credential.Token, "invalid_request", 400, false},
		{"/apiv2/clients", credential.Token, `"success":false`, 200, false},
	} {
		request := httptest.NewRequest(http.MethodGet, test.path, nil)
		request.Header.Set("Token", test.token)
		request.Host = "untrusted.example.test"
		request.Header.Set("X-Forwarded-Host", "untrusted.example.test")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		body := response.Body.String()
		requireOwnerHTTPResponse(t, response, test, credential.Token)
		if response.Code == 404 {
			if unavailable != "" && body != unavailable {
				t.Fatal("unknown and foreign details have different public errors")
			}
			unavailable = body
		}
	}
}

func requireOwnerHTTPResponse(t *testing.T, response *httptest.ResponseRecorder, test ownerReadHTTPCase, token string) {
	t.Helper()
	body := response.Body.String()
	if response.Code != test.status || !strings.Contains(body, test.want) || strings.Contains(body, "untrusted.example.test") {
		t.Fatal("owner HTTP response, authentication or public endpoint authority differs")
	}
	if strings.HasPrefix(test.path, "/apiv2/bot/v1/") && (response.Header().Get("Cache-Control") != "no-store" || !strings.Contains(response.Header().Get("Content-Type"), "application/json")) {
		t.Fatal("owner response reached an HTML/cacheable fallback")
	}
	for _, forbidden := range []string{"synthetic-vpn-secret", "synthetic private description", token} {
		if strings.Contains(body, forbidden) {
			t.Fatal("native credentials, description or integration token entered a read response")
		}
	}
	if !test.private && strings.Contains(body, "synthetic-owner-secret") {
		t.Fatal("a list, foreign owner or error exposed a native subscription secret")
	}
}

func TestOwnerReadHTTPRejectsInvalidQueryBeforeCallingAdapter(t *testing.T) {
	for _, path := range []string{
		"/capabilities?invalid=%zz", "/access-profiles/id?invalid=%zz", "/access-profiles?limit=%zz",
		"/customers/customer-one/subscriptions?unexpected=1", "/customers/customer-one/subscriptions?cursor=",
		"/customers/customer-one/subscriptions?limit=101", "/customers/customer-one/subscriptions?cursor=" + strings.Repeat("x", 2049),
		"/subscriptions/bs_example", "/subscriptions/bs_example?customer_ref=", "/subscriptions/bs_example?customer_ref=one&extra=1",
		"/subscriptions/bs_example?customer_ref=one&customer_ref=two", "/subscriptions/bs_example?customer_ref=%zz",
	} {
		service := &syntheticBotReads{}
		engine := gin.New()
		RegisterBotReads(engine.Group("/bot/v1"), service)
		request := httptest.NewRequest(http.MethodGet, "/bot/v1"+path, nil)
		request.Header.Set("Token", "synthetic-credential")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest || service.calls != 0 {
			t.Fatal("ambiguous owner request reached the adapter")
		}
	}
}
