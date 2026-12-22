package api

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/util"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
)

const (
	panelTestURL      = "https://panel.test"
	settingsPath      = "/api/settings"
	tokenSettingsPath = "/apiv2/settings"
	credentialPath    = "/api/changePass"
)

func sessionCall(h http.Handler, path string, form url.Values, session *http.Cookie, token string) *httptest.ResponseRecorder {
	method := http.MethodGet
	if form != nil {
		method = http.MethodPost
	}
	req := httptest.NewRequest(method, panelTestURL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", panelTestURL)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	if session != nil {
		req.AddCookie(session)
	}
	if token != "" {
		req.Header.Set("Token", token)
	}
	response := httptest.NewRecorder()
	h.ServeHTTP(response, req)
	return response
}

func sessionResponse(t testing.TB, response *httptest.ResponseRecorder, success bool) Msg {
	t.Helper()
	var result Msg
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Success != success {
		t.Fatalf("unexpected panel response, status %d, want success %t", response.Code, success)
	}
	return result
}

func signIntoPanel(t testing.TB, h http.Handler, name, password string) *http.Cookie {
	t.Helper()
	login := sessionCall(h, "/api/login", url.Values{"user": {name}, "pass": {password}}, nil, "")
	sessionResponse(t, login, true)
	return findSessionCookie(t, login.Result())
}

func requirePanelStatus(t testing.TB, h http.Handler, session *http.Cookie, status int) {
	t.Helper()
	if resp := sessionCall(h, settingsPath, nil, session, ""); resp.Code != status {
		t.Fatalf("session status %d, want %d", resp.Code, status)
	}
}

func credentialForm(old, name, password string) url.Values {
	return url.Values{"oldPass": {old}, "newUsername": {name}, "newPass": {password}}
}

func TestWebCredentialRotationIsScopedToTheAuthenticatedUser(t *testing.T) {
	engine := loginEngine(t)
	other := model.User{Username: "another", Password: "legacy-fixture"}
	if err := database.GetDB().Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	otherCookie := signIntoPanel(t, engine, other.Username, other.Password)
	if err := database.GetDB().First(&other, other.Id).Error; err != nil || !util.IsHashedPassword(other.Password) {
		t.Fatal("legacy password was not upgraded before signing its session")
	}
	admin := signIntoPanel(t, engine, "admin", "admin")
	tokenResponse := sessionCall(engine, "/api/addToken", url.Values{"expiry": {"1"}}, admin, "")
	token, _ := sessionResponse(t, tokenResponse, true).Obj.(string)
	if token == "" {
		t.Fatal("missing API token")
	}
	for _, name := range []string{"admin", "renamed"} {
		oldPass := "admin"
		if name != "admin" {
			oldPass = "FirstChange123"
		}
		form := credentialForm(oldPass, name, "FirstChange123")
		form.Set("id", "2") // a form cannot select the other administrator
		changed := sessionCall(engine, credentialPath, form, admin, "")
		sessionResponse(t, changed, true)
		next := findSessionCookie(t, changed.Result())
		if !next.Secure || !next.HttpOnly || next.SameSite != http.SameSiteStrictMode || next.Path != "/" || next.MaxAge != admin.MaxAge {
			t.Fatal("credential change altered session security or lifetime")
		}
		requirePanelStatus(t, engine, admin, http.StatusUnauthorized)
		requirePanelStatus(t, engine, next, http.StatusOK)
		requirePanelStatus(t, engine, otherCookie, http.StatusOK)
		sessionResponse(t, sessionCall(engine, tokenSettingsPath, nil, nil, token), true)
		sessionResponse(t, sessionCall(engine, tokenSettingsPath, nil, next, ""), false)
		admin = next
	}
	fresh := signIntoPanel(t, engine, "renamed", "FirstChange123")
	requirePanelStatus(t, engine, fresh, http.StatusOK)
}

func TestFailedCredentialChangeAndCLIReset(t *testing.T) {
	engine := loginEngine(t)
	user := &service.UserService{}
	if err := database.GetDB().Create(&model.User{Username: "taken", Password: "unused"}).Error; err != nil {
		t.Fatal(err)
	}
	admin := signIntoPanel(t, engine, "admin", "admin")
	for _, form := range []url.Values{
		credentialForm("wrong", "admin", "unused"),
		credentialForm("admin", "", "unused"),
		credentialForm("admin", "admin", ""),
		credentialForm("admin", "taken", "unused"),
	} {
		resp := sessionCall(engine, credentialPath, form, admin, "")
		sessionResponse(t, resp, false)
		requirePanelStatus(t, engine, admin, http.StatusOK)
	}
	if err := user.UpdateFirstUser("admin", "UpdatedFromCLI123"); err != nil {
		t.Fatal(err)
	}
	requirePanelStatus(t, engine, admin, http.StatusUnauthorized)
	fresh := signIntoPanel(t, engine, "admin", "UpdatedFromCLI123")
	requirePanelStatus(t, engine, fresh, http.StatusOK)
	if resp := sessionCall(engine, credentialPath, credentialForm("UpdatedFromCLI123", "admin", "new"), admin, ""); resp.Code != http.StatusUnauthorized {
		t.Fatal("a revoked cookie was allowed to change credentials")
	}
	requirePanelStatus(t, engine, fresh, http.StatusOK)
}

func TestCredentialChangeDuringSessionIssuance(t *testing.T) {
	engine := loginEngine(t)
	svc := &service.UserService{}
	pending, err := svc.Login("admin", "admin", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	engine.GET("/pending", func(c *gin.Context) {
		if err := SetLoginUser(c, pending, 0); err != nil {
			t.Fatal(err)
		}
	})
	// Pause either path immediately before signing the authenticated snapshot.
	// An intervening CLI reset must revoke even a cookie issued afterwards.
	for _, path := range []string{"login", "change"} {
		if path == "change" {
			current, err := svc.Login("admin", "admin", "127.0.0.1")
			if err != nil {
				t.Fatal(err)
			}
			pending, err = svc.ChangePass(current, "admin", "admin", "admin")
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := svc.UpdateFirstUser("admin", "admin"); err != nil {
			t.Fatal(err)
		}
		delayed := sessionCall(engine, "/pending", nil, nil, "")
		requirePanelStatus(t, engine, findSessionCookie(t, delayed.Result()), http.StatusUnauthorized)
		if _, err := svc.ChangePass(pending, "admin", "admin", "stale"); err == nil {
			t.Fatal("a stale credential update overwrote a concurrent reset")
		}
	}
}

func TestPanelCookieHasOnlyIDProofAndRevocableSession(t *testing.T) {
	engine := loginEngine(t)
	admin := signIntoPanel(t, engine, "admin", "admin")
	req := httptest.NewRequest(http.MethodGet, panelTestURL+settingsPath, nil)
	req.AddCookie(admin)
	store := cookie.NewStore([]byte(loginTestKey))
	session, err := store.Get(req, "s-ui")
	if err != nil {
		t.Fatal(err)
	}
	proof, _ := session.Values[loginProof].([]byte)
	id, _ := session.Values[loginID].(uint)
	token, _ := session.Values[loginSession].(string)
	if token == "" || len(session.Values) != 3 || len(proof) != sha256.Size || id == 0 {
		t.Fatal("cookie should contain only the numeric ID, opaque proof and session handle")
	}
	for _, fields := range []map[interface{}]interface{}{
		{"LOGIN_USER": "admin"},
		{loginID: id, loginProof: make([]byte, sha256.Size), loginSession: token},
		{loginID: id, loginProof: proof},
	} {
		session.Values = fields
		rec := httptest.NewRecorder()
		if err := store.Save(req, rec, session); err != nil {
			t.Fatal(err)
		}
		requirePanelStatus(t, engine, findSessionCookie(t, rec.Result()), http.StatusUnauthorized)
	}
}
