package sub

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"html/template"
	"net/http"
	"strings"

	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
)

//go:embed import.html
var importHTML string

var importTemplate = template.Must(template.New("import").Parse(importHTML))

type importView struct {
	service.ImportApp
	Format, Nonce string
	Text          importText
}

func importFormat(format string) bool {
	return format == "import-clash" || format == "import-happ"
}

func (s *SubHandler) importPage(c *gin.Context, format string) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Robots-Tag", "noindex, nofollow")
	c.Header("X-Content-Type-Options", "nosniff")
	if _, err := s.SubService.getClientBySubId(c.Param("subid")); err != nil {
		subscriptionFailure(c, err)
		return
	}
	kind := strings.TrimPrefix(format, "import-")
	apps, err := s.SettingService.EnabledImportApps()
	if err != nil {
		subscriptionFailure(c, err)
		return
	}
	app, enabled := apps[kind]
	if !enabled {
		subscriptionFailure(c, errNoActiveSubscription)
		return
	}
	var buf bytes.Buffer
	nonce := make([]byte, 18)
	rand.Read(nonce)
	name := map[string]string{"clash": "Clash Mi", "happ": "Happ"}[kind]
	text := importLanguage(c.GetHeader("Accept-Language"), name)
	c.Header("Content-Language", text.Lang)
	c.Writer.Header().Add("Vary", "Accept-Language")
	view := importView{ImportApp: app, Format: kind, Text: text, Nonce: base64.StdEncoding.EncodeToString(nonce)}
	if err := importTemplate.Execute(&buf, view); err != nil {
		subscriptionFailure(c, err)
		return
	}
	c.Header("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+view.Nonce+"'; style-src 'nonce-"+view.Nonce+"'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	c.Writer.Header().Del("Content-Disposition")
	c.Header("Content-Type", "text/html; charset=utf-8")
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		return
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", buf.Bytes())
}
