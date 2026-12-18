package api

import (
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func TestPanelSessionLooksUpCredentialsOncePerRequest(t *testing.T) {
	engine := loginEngine(t)
	admin := signIntoPanel(t, engine, "admin", "admin")
	response := sessionCall(engine, "/api/addToken", url.Values{"expiry": {"1"}}, admin, "")
	token, _ := sessionResponse(t, response, true).Obj.(string)
	engine.GET("/repeat", func(c *gin.Context) {
		if !IsLogin(c) || GetLoginUser(c) != "admin" || authenticatedUser(c) == nil {
			t.Fatal("request did not reuse the authenticated user")
		}
	})
	var reads atomic.Int32
	if err := database.GetDB().Callback().Query().Before("gorm:query").Register("test:session-reads", func(query *gorm.DB) {
		if query.Statement.Table == "users" {
			reads.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	sessionResponse(t, sessionCall(engine, tokenSettingsPath, nil, admin, token), true)
	requirePanelStatus(t, engine, nil, http.StatusUnauthorized)
	if reads.Load() != 0 {
		t.Fatal("APIV2 or anonymous request read panel credentials")
	}
	for i := int32(1); i <= 2; i++ {
		if sessionCall(engine, "/repeat", nil, admin, "").Code != http.StatusOK || reads.Load() != i {
			t.Fatal("expected one credential lookup per signed browser request")
		}
	}
}

// Both measurements use the same signed cookie and Gin routing. The second
// includes the per-request database lookup, HMAC and repeated handler checks.
func BenchmarkPanelSession(b *testing.B) {
	engine := loginEngine(b)
	admin := signIntoPanel(b, engine, "admin", "admin")
	engine.GET("/decode", func(c *gin.Context) {
		if sessions.Default(c).Get(loginID) == nil {
			b.Fatal("missing session")
		}
	})
	engine.GET("/verify", func(c *gin.Context) {
		if !IsLogin(c) || GetLoginUser(c) != "admin" {
			b.Fatal("invalid session")
		}
	})
	for _, path := range []string{"decode", "verify"} {
		b.Run(path, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				sessionCall(engine, "/"+path, nil, admin, "")
			}
		})
	}
}
