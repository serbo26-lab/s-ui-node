package sub

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"html/template"
	"net/http"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
)

//go:embed import.html
var importHTML string

//go:embed shadowrocket_install.html
var installHTML string

var importTemplate = parseImportTemplates()

func parseImportTemplates() *template.Template {
	t := template.Must(template.New("import").Parse(importHTML))
	template.Must(t.New(service.ShadowrocketApp).Parse(installHTML))
	return t
}

var importNames = map[string]string{"clash": "Clash Mi", "happ": "Happ", service.ShadowrocketApp: "Shadowrocket"}

const (
	importPrefix       = "import-"
	importShadowrocket = importPrefix + service.ShadowrocketApp
)

type importView struct {
	service.ImportApp
	Format, Nonce string
	Text          importText
}

func importFormat(format string) bool {
	kind, prefix := strings.CutPrefix(format, importPrefix)
	return prefix && importNames[kind] != ""
}

// Keep existing installation URLs on exactly the same policy as the catalog.
func (s *SubHandler) shadowrocketInstall(c *gin.Context) {
	s.importPage(c, importShadowrocket)
}

func (s *SubHandler) importPage(c *gin.Context, format string) {
	subscriptionPrivacy(c)
	client, err := s.SubService.getClientBySubId(c.Param("subid"))
	if err != nil {
		subscriptionFailure(c, err)
		return
	}
	kind := strings.TrimPrefix(format, importPrefix)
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
	view := importView{ImportApp: app, Format: kind, Text: importLanguage(c.GetHeader("Accept-Language"), importNames[kind]), Nonce: rand.Text()}
	var buf bytes.Buffer
	if err = s.renderImport(&buf, view, client); err != nil {
		subscriptionFailure(c, err)
		return
	}
	c.Header("Content-Language", view.Text.Lang)
	c.Writer.Header().Add("Vary", "Accept-Language")
	policy := "default-src 'none'; script-src 'nonce-" + view.Nonce + "'; style-src 'nonce-" + view.Nonce + "'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'"
	if kind == service.ShadowrocketApp {
		policy += "; img-src data:"
	}
	c.Header("Content-Security-Policy", policy)
	c.Writer.Header().Del("Content-Disposition")
	c.Header("Content-Type", "text/html; charset=utf-8")
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		return
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", buf.Bytes())
}

func (s *SubHandler) renderImport(buf *bytes.Buffer, page importView, client *model.Client) error {
	if page.Format != service.ShadowrocketApp {
		return importTemplate.Execute(buf, page)
	}
	view, err := s.shadowrocketView(page, client)
	if err != nil {
		return err
	}
	return importTemplate.ExecuteTemplate(buf, service.ShadowrocketApp, view)
}
