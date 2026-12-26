package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
)

func personalWGForm(owner string) url.Values {
	key := func(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }
	return url.Values{"id": {"1"}, "owner": {owner}, "profileId": {"0"}, "revision": {""}, "name": {"demo"}, "action": {"save"},
		"config": {`[Interface]
PrivateKey=` + key(42) + `
Address=192.0.2.3/32
[Peer]
PublicKey=` + key(12) + `
PresharedKey=` + key(44) + `
Endpoint=wg.example.test:51820
AllowedIPs=192.0.2.0/24
`}}
}

func assertWGRedacted(t *testing.T, body []byte) {
	t.Helper()
	for _, line := range strings.Split(personalWGForm("").Get("config"), "\n") {
		key, value, _ := strings.Cut(line, "=")
		if strings.HasSuffix(key, "Key") && bytes.Contains(body, []byte(value)) {
			t.Fatal("WG secret found in admin data")
		}
	}
}

func checkPersonalWGList(t *testing.T, r *httptest.ResponseRecorder, expected int) service.PersonalWGList {
	t.Helper()
	assertWGRedacted(t, r.Body.Bytes())
	sessionResponse(t, r, true)
	var m struct{ Obj service.PersonalWGList }
	if err := json.Unmarshal(r.Body.Bytes(), &m); err != nil || m.Obj.Owner == "" || len(m.Obj.Profiles) != expected || r.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("bad personal WG response")
	}
	return m.Obj
}

func assertWGCredentialsRequired(t *testing.T, h http.Handler, path string, form url.Values, needsSession bool) {
	t.Helper()
	for _, body := range []url.Values{nil, form} {
		req := path
		if body == nil {
			req += "?id=1"
		}
		denied := sessionCall(h, req, body, nil, "invalid")
		if needsSession {
			if denied.Code != http.StatusUnauthorized {
				t.Fatal("missing session accepted")
			}
		} else {
			sessionResponse(t, denied, false)
		}
	}
}

func TestPersonalWGAPIs(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	h, apis := srEditorAPIs(t)
	db := database.GetDB()
	if err := db.Create(&model.Client{Name: "client", Enable: true, Config: json.RawMessage("{}"), Links: json.RawMessage("[]"), Inbounds: json.RawMessage("[]")}).Error; err != nil {
		t.Fatal(err)
	}
	for _, a := range apis {
		path := a.base + personalWGPath
		get := func(expected int) service.PersonalWGList {
			return checkPersonalWGList(t, sessionCall(h, path+"?id=1", nil, a.cookie, a.token), expected)
		}
		save := func(f url.Values) *httptest.ResponseRecorder {
			return sessionCall(h, path, f, a.cookie, a.token)
		}
		empty := get(0)
		form := personalWGForm(empty.Owner)
		assertWGCredentialsRequired(t, h, path, form, a.cookie != nil)
		for _, key := range []string{"unknown", "id", "owner", "config"} {
			invalid := personalWGForm(empty.Owner)
			invalid.Add(key, "bad")
			sessionResponse(t, save(invalid), false)
		}
		invalid := personalWGForm(empty.Owner)
		invalid.Set("config", invalid.Get("config")+"\nS1=9")
		result := save(invalid)
		assertWGRedacted(t, result.Body.Bytes())
		sessionResponse(t, result, false)
		sessionResponse(t, sessionCall(h, path+"?id=1", form, a.cookie, a.token), false)
		get(0)
		added := checkPersonalWGList(t, save(form), 1)
		info := get(1).Profiles[0]
		if info.ID == 0 || info.Revision != added.Profiles[0].Revision || !info.HasPSK {
			t.Fatal("saved list does not match loaded list")
		}
		form.Set("profileId", strconv.Itoa(int(info.ID)))
		form.Set("revision", info.Revision)
		form.Set("name", "renamed")
		form.Set("config", "")
		sessionResponse(t, save(form), false)
		form.Del("config")
		renamed := checkPersonalWGList(t, save(form), 1)
		if !renamed.Profiles[0].HasPSK {
			t.Fatal("rename dropped PSK")
		}
		sessionResponse(t, save(form), false)
		form.Set("revision", renamed.Profiles[0].Revision)
		form.Set("action", "delete")
		form.Del("name")
		checkPersonalWGList(t, save(form), 0)
		get(0)
	}
	var events []model.Changes
	if err := db.Where("key=?", "personalWG").Find(&events).Error; err != nil || len(events) != 6 {
		t.Fatal("missing audit events", err, len(events))
	}
	audit, _ := json.Marshal(events)
	assertWGRedacted(t, audit)
	if bytes.Contains(audit, []byte("renamed")) {
		t.Fatal("profile details persisted to logs")
	}
}

// Revoke exactly while the server is reading the client's configuration.
type wgLogoutOnRead struct {
	*strings.Reader
	logout func()
}

func (r *wgLogoutOnRead) Read(p []byte) (int, error) {
	if r.logout != nil {
		r.logout()
		r.logout = nil
	}
	return r.Reader.Read(p)
}

func TestPersonalWGRecheckAfterUpload(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	h, apis := srEditorAPIs(t)
	db := database.GetDB()
	if err := db.Create(&model.Client{Name: "client"}).Error; err != nil {
		t.Fatal(err)
	}
	empty, err := service.ListPersonalWG(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	encoded := personalWGForm(empty.Owner).Encode()
	for _, a := range apis {
		handler := h
		req := httptest.NewRequest(http.MethodPost, panelTestURL+a.base+personalWGPath, nil)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", panelTestURL)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		if a.cookie != nil {
			req.AddCookie(a.cookie)
			req.Body = io.NopCloser(&wgLogoutOnRead{strings.NewReader(encoded), func() {
				if err := db.Where("username = ?", "admin").Delete(&model.Session{}).Error; err != nil {
					t.Fatal(err)
				}
			}})
		} else {
			req.Header.Set("Token", a.token)
			engine := gin.New()
			auth := NewAPIv2Handler(engine.Group(a.base))
			handler = engine
			req.Body = io.NopCloser(&revokeOnRead{Reader: strings.NewReader(encoded), a: auth})
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if msg := sessionResponse(t, response, false); msg.Msg != "wgRequest" {
			t.Fatal("expected expired write authorization")
		}
	}
	var count int64
	if err := db.Model(&model.PersonalWGProfile{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("upload accepted after revocation")
	}
}

func TestPersonalWGCreateRevision(t *testing.T) {
	form := personalWGForm("fixture")
	if _, ok := readWGChange(form); !ok {
		t.Fatal("empty revision must be accepted on create")
	}
	form.Del("revision")
	if _, ok := readWGChange(form); ok {
		t.Fatal("missing revision accepted despite the documented request contract")
	}
}
