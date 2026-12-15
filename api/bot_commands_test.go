package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/botentitlement"
	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/gin-gonic/gin"
)

type commandHTTPFixture struct {
	engine                *gin.Engine
	credential            botintegration.IssuedCredential
	readToken, adminToken string
	request               botentitlement.Request
}

func nativeCommandHTTP(t *testing.T) commandHTTPFixture {
	t.Helper()
	_, admin := apiv2TestServer(t)
	db := database.GetDB()
	if err := db.Create(&model.Client{Id: 77, Name: "synthetic-secret", Group: "exact-paid", Enable: true, Config: json.RawMessage(`{}`), Inbounds: json.RawMessage(`[]`)}).Error; err != nil {
		t.Fatal(err)
	}
	reads := botintegration.New(db)
	credential, err := reads.Issue(context.Background(), "", []string{"exact-paid"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	readonly, err := reads.Issue(context.Background(), credential.IntegrationID, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := reads.SetCommandGrant(context.Background(), credential.IntegrationID, credential.CredentialID, botintegration.RenewCommand, true); err != nil {
		t.Fatal(err)
	}
	binding, err := reads.Bind(context.Background(), botintegration.BindRequest{IntegrationID: credential.IntegrationID, CustomerRef: "customer-one", ClientID: 77, Kind: "paid"})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := reads.Profile(context.Background(), credential.Token, binding.ProfileID)
	if err != nil {
		t.Fatal(err)
	}
	order := "order-one"
	request := botentitlement.Request{Command: botentitlement.Command{Version: "1", PanelID: credential.PanelID, OperationID: "operation-one", OrderRef: &order,
		CustomerRef: "customer-one", SubscriptionID: binding.ID, ProfileID: binding.ProfileID, Kind: "renew", Renew: &botentitlement.RenewalTerms{Days: 30, TrafficAction: "unlimited"}},
		Execution: botentitlement.AttemptContext{ID: "attempt-one", ExpectedRevision: 1, ProfileRevision: &profile.Revision}}
	engine := gin.New()
	engine.NoRoute(UnsupportedBotRead)
	RegisterBotCommands(engine.Group("/apiv2/bot/v1"), botentitlement.New(db))
	RegisterBotReads(engine.Group("/apiv2/bot/v1"), reads)
	return commandHTTPFixture{engine: engine, credential: credential, readToken: readonly.Token, adminToken: admin, request: request}
}

type commandHTTPCase struct {
	method, path, token, contentType, body string
	status                                 int
	want                                   string
}

func commandHTTP(t *testing.T, f commandHTTPFixture, test commandHTTPCase) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(test.method, "/apiv2/bot/v1"+test.path, strings.NewReader(test.body))
	request.Header.Set("Token", test.token)
	request.Header.Set("Content-Type", test.contentType)
	response := httptest.NewRecorder()
	f.engine.ServeHTTP(response, request)
	if response.Code != test.status || !strings.Contains(response.Body.String(), test.want) || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("scoped command HTTP response or cache boundary differs")
	}
	for _, private := range []string{test.token, "synthetic-secret"} {
		if strings.Contains(response.Body.String(), private) {
			t.Fatal("command response exposed credentials")
		}
	}
	return response
}

func TestBotCommandHTTPPreservesNativeDecisionAndExcludesAdministratorCredentials(t *testing.T) {
	f := nativeCommandHTTP(t)
	encoded, err := json.Marshal(f.request)
	if err != nil {
		t.Fatal(err)
	}
	body := string(encoded)
	commandHTTP(t, f, commandHTTPCase{http.MethodPost, "/commands", f.adminToken, "application/json", body, 401, "integration_unauthorized"})
	commandHTTP(t, f, commandHTTPCase{http.MethodPost, "/commands", f.readToken, "application/json", body, 403, "command_not_allowed"})
	first := commandHTTP(t, f, commandHTTPCase{http.MethodPost, "/commands", f.credential.Token, "application/json", body, 200, `"operation_state":"committed"`})
	replay := commandHTTP(t, f, commandHTTPCase{http.MethodPost, "/commands", f.credential.Token, "application/json", body, 200, `"operation_state":"committed"`})
	if first.Body.String() != replay.Body.String() {
		t.Fatal("identical HTTP retry returned a different immutable decision")
	}
	commandHTTP(t, f, commandHTTPCase{http.MethodGet, "/commands/operation-one?customer_ref=customer-one", f.credential.Token, "", "", 200, `"operation_state":"committed"`})
	commandHTTP(t, f, commandHTTPCase{http.MethodGet, "/commands/operation-one?customer_ref=customer-two", f.credential.Token, "", "", 404, "resource_unavailable"})
	commandHTTP(t, f, commandHTTPCase{http.MethodGet, "/subscriptions/" + f.request.Command.SubscriptionID + "/entitlement-context?customer_ref=customer-one", f.credential.Token, "", "", 200, `"control_known":false`})
	commandHTTP(t, f, commandHTTPCase{http.MethodGet, "/subscriptions/" + f.request.Command.SubscriptionID + "/entitlement-context?customer_ref=customer-two", f.credential.Token, "", "", 404, "resource_unavailable"})
	f.request.Command.Renew.Days++
	encoded, err = json.Marshal(f.request)
	if err != nil {
		t.Fatal(err)
	}
	commandHTTP(t, f, commandHTTPCase{http.MethodPost, "/commands", f.credential.Token, "application/json", string(encoded), 409, "operation_conflict"})
}

func TestBotCommandHTTPRejectsAmbiguousBodiesAndQueries(t *testing.T) {
	f := nativeCommandHTTP(t)
	for _, test := range []struct{ method, path, contentType, body string }{
		{http.MethodPost, "/commands", "text/plain", "{}"},
		{http.MethodPost, "/commands?ignored=1", "application/json", "{}"},
		{http.MethodPost, "/commands", "application/json", `{"command":{},"command":{}}`},
		{http.MethodPost, "/commands", "application/json", strings.Repeat(" ", 65537)},
		{http.MethodGet, "/commands/operation-one?customer_ref=customer-one&customer_ref=customer-two", "", ""},
		{http.MethodGet, "/commands/operation-one?customer_ref=customer-one&attempt_id=", "", ""},
		{http.MethodGet, "/commands/operation-one?customer_ref=customer-one&unknown=1", "", ""},
	} {
		commandHTTP(t, f, commandHTTPCase{test.method, test.path, f.credential.Token, test.contentType, test.body, 400, "invalid_request"})
	}
}
