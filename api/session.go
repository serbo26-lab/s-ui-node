package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/http"
	"strings"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
)

const loginSession = "LOGIN_SESSION"

// BaseSessionOptions are the cookie attributes that do not depend on the
// request, so the session store and every login share one definition.
//
// HttpOnly keeps the session out of reach of script: the panel renders
// operator-supplied strings in several places, and without it any one of them
// turning into an XSS hands over the session outright. The frontend router
// used to read this cookie to decide whether it was logged in, which is why
// this could not be set before; it now tracks that itself.
//
// SameSite=Strict is safe in both HTTP and HTTPS mode -- it has nothing to do
// with TLS -- and stops a cross-site request from carrying the session at all.
func BaseSessionOptions(maxAgeMinutes int) sessions.Options {
	o := sessions.Options{
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
	if maxAgeMinutes > 0 {
		o.MaxAge = maxAgeMinutes * 60
	}
	return o
}

// NewSessionStore creates the cookie store that holds the panel's sessions.
// web.go and the tests both get theirs here, so there is one configuration.
//
// The library keeps a session's lifetime twice. The store's options turn into
// the Max-Age attribute, which only tells the browser when to forget the
// cookie. The cookie codecs compare the signed login time of every incoming
// cookie with the clock, and that is the limit the server applies itself.
// Options() changes the first only, so the codecs stayed at the library's 30
// days and a copied session cookie was accepted long after the configured age
// had passed and the browser had discarded its own.
//
// The codecs are left alone when no session age is configured: the browser
// gets no Max-Age and the server keeps the 30 days as its limit. Passing 0 to
// a codec would not mean "no age set" but "never expires".
func NewSessionStore(secret []byte, maxAgeMinutes int) sessions.Store {
	store := cookie.NewStore(secret)
	o := BaseSessionOptions(maxAgeMinutes)
	store.Options(o)
	if o.MaxAge > 0 {
		if s, ok := store.(interface{ MaxAge(age int) }); ok {
			s.MaxAge(o.MaxAge)
		}
	}
	return store
}

func sessionOptions(c *gin.Context, maxAgeMinutes int) sessions.Options {
	o := BaseSessionOptions(maxAgeMinutes)
	o.Secure = requestIsHTTPS(c)
	return o
}

// requestIsHTTPS reports whether the browser reached the panel over TLS.
//
// It must be derived per request, never hardcoded: a browser will not send a
// Secure cookie over plain HTTP, so a fixed true breaks login on every
// HTTP-only install, and a fixed false gives up the protection on HTTPS ones.
//
// Behind a reverse proxy the panel itself speaks plain HTTP, so the forwarded
// scheme is the only evidence there. It is believed only from a trusted proxy
// -- otherwise anyone able to reach an HTTP-only panel directly could set the
// header and make the browser refuse to send the cookie back, locking the
// operator out of their own panel.
func requestIsHTTPS(c *gin.Context) bool {
	if c.Request.TLS != nil {
		return true
	}
	if !strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		return false
	}
	return isTrustedProxy(c)
}

const (
	loginID    = "LOGIN_ID"
	loginProof = "LOGIN_PROOF"
)

type loginStateKey struct{}

type loginState struct {
	sign    func(*model.User) []byte
	checked bool
	err     error
	user    *model.User
}

// BindAdminSessions keeps the server key out of the signed, readable cookie.
// Register only for the panel API and HTML routes. Login validation then costs
// a lookup of the revocable session and its bound account, without bcrypt.
func BindAdminSessions(secret []byte) gin.HandlerFunc {
	derive := hmac.New(sha256.New, secret)
	derive.Write([]byte("s-ui/panel/credentials/v1"))
	key := derive.Sum(nil)
	sign := func(user *model.User) []byte {
		h := hmac.New(sha256.New, key)
		prefix := binary.BigEndian.AppendUint64(nil, uint64(user.Id))
		prefix = binary.BigEndian.AppendUint64(prefix, uint64(len(user.Username)))
		h.Write(prefix)
		h.Write([]byte(user.Username))
		h.Write([]byte(user.Password))
		return h.Sum(nil)
	}
	return func(c *gin.Context) {
		if len(secret) != 0 {
			c.Set(loginStateKey{}, &loginState{sign: sign})
		}
	}
}

func currentLogin(c *gin.Context) *loginState {
	value, _ := c.Get(loginStateKey{})
	state, _ := value.(*loginState)
	return state
}

func SetLoginUser(c *gin.Context, user *model.User, maxAge int) error {
	state := currentLogin(c)
	if state == nil || user == nil || user.Id == 0 || user.Password == "" {
		return errors.New("missing login credentials or session binding")
	}
	s := sessions.Default(c)
	s.Clear()
	token, err := (&service.UserService{}).NewSession(user.Username, maxAge)
	if err != nil {
		return err
	}
	s.Set(loginSession, token)
	s.Set(loginID, user.Id)
	s.Set(loginProof, state.sign(user))
	s.Options(sessionOptions(c, maxAge))
	if err := s.Save(); err != nil {
		_ = (&service.UserService{}).EndSession(token)
		return err
	}
	state.checked, state.user = true, user
	return nil
}

func authenticatedUser(c *gin.Context) *model.User {
	state := currentLogin(c)
	if state == nil {
		return nil
	}
	if state.checked {
		return state.user
	}
	state.checked = true
	s := sessions.Default(c)
	id, _ := s.Get(loginID).(uint)
	proof, _ := s.Get(loginProof).([]byte)
	if id == 0 || len(proof) != sha256.Size {
		return nil
	}
	token, _ := s.Get(loginSession).(string)
	name, err := (&service.UserService{}).SessionUser(token)
	if err != nil || name == "" {
		state.err = err
		return nil
	}
	var user model.User
	err = database.GetDB().Select("id, username, password").First(&user, id).Error
	if err != nil && !database.IsNotFound(err) {
		state.err = err
	}
	if err != nil || name != user.Username || user.Password == "" || !hmac.Equal(proof, state.sign(&user)) {
		return nil
	}
	state.user = &user
	return state.user
}

func SetMaxAge(c *gin.Context) error {
	s := sessions.Default(c)
	s.Options(sessionOptions(c, 0))
	return s.Save()
}

// GetLoginUser returns the name of the user this request is logged in as, or
// "" if it is not logged in.
//
// The signature on the cookie shows that the panel issued it once, and no more
// than that. While the cookie held the username and that was taken at its
// word, a copy stayed good after a logout, after the password was changed and
// even after the username was gone, for as long as the signature was accepted.
// The cookie now holds a token that is looked up for every request, in a
// record the server is able to remove.
func GetLoginUser(c *gin.Context) string {
	if user := authenticatedUser(c); user != nil {
		return user.Username
	}
	return ""
}

func sessionUser(c *gin.Context) (string, error) {
	name := GetLoginUser(c)
	if state := currentLogin(c); state != nil {
		return name, state.err
	}
	return "", nil
}

func IsLogin(c *gin.Context) bool {
	return GetLoginUser(c) != ""
}

func ClearSession(c *gin.Context) error {
	if state := currentLogin(c); state != nil {
		state.checked, state.user = true, nil
	}
	s := sessions.Default(c)
	// The expired cookie sent below makes this browser forget its copy and
	// does nothing about any other. Ending the session is done here.
	var err error
	if token, ok := s.Get(loginSession).(string); ok {
		err = (&service.UserService{}).EndSession(token)
	}
	s.Clear()
	// Same attributes as the cookie being replaced. A browser matches the
	// deletion against Path and Secure, so an expiry written with different
	// attributes leaves the original cookie in place.
	o := sessionOptions(c, 0)
	o.MaxAge = -1
	s.Options(o)
	s.Save()
	return err
}
