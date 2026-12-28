package sub

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
	"github.com/skip2/go-qrcode"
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
	happFile           = "happ-routing"
	importPrefix       = "import-"
	importShadowrocket = importPrefix + service.ShadowrocketApp
)

type importView struct {
	service.ImportApp
	Format, Nonce      string
	Text               importText
	QR                 map[string]string
	HappName, HappLink string
}

func importFormat(format string) bool {
	kind, prefix := strings.CutPrefix(format, importPrefix)
	return format == happFile || (prefix && importNames[kind] != "")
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
	if format == happFile {
		kind = model.SubscriptionHapp
	}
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
	if kind == model.SubscriptionHapp && s.happRouting(c, format, &view) {
		return
	}
	if kind != service.ShadowrocketApp && c.Request.Method == http.MethodGet {
		publicBase, _ := s.SettingService.GetSubURI()
		view.QR = importQRCodes(c.Request, publicBase, kind)
	}
	var buf bytes.Buffer
	if err = s.renderImport(&buf, view, client); err != nil {
		subscriptionFailure(c, err)
		return
	}
	c.Header("Content-Language", view.Text.Lang)
	c.Writer.Header().Add("Vary", "Accept-Language")
	policy := "default-src 'none'; script-src 'nonce-" + view.Nonce + "'; style-src 'nonce-" + view.Nonce + "'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; img-src data:"
	c.Header("Content-Security-Policy", policy)
	c.Writer.Header().Del("Content-Disposition")
	c.Header("Content-Type", "text/html; charset=utf-8")
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		return
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", buf.Bytes())
}

// The file and the explicit install action share the same access checks and
// payload. Neither is attached to a regular subscription refresh.
func (s *SubHandler) happRouting(c *gin.Context, format string, view *importView) bool {
	profile := s.SettingService.PublishedHappProfile()
	if profile == nil {
		if format == happFile {
			subscriptionFailure(c, errNoActiveSubscription)
			return true
		}
		return false
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		subscriptionFailure(c, err)
		return true
	}
	if format != happFile {
		view.HappName = profile.Name
		view.HappLink = "happ://routing/onadd/" + base64.RawURLEncoding.EncodeToString(raw)
		return false
	}
	c.Header("Content-Disposition", `attachment; filename="happ-routing.json"`)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Type", "application/json; charset=utf-8")
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
	} else {
		c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
	}
	return true
}

// A reverse proxy may rewrite the subscription host or mount path. The page
// only reveals a code matching its own copy link, including URL escapes.
func importQRCodes(r *http.Request, publicBase, kind string) map[string]string {
	codes := make(map[string]string)
	add := func(path string) {
		address := path + "?format=" + kind
		key := base64.StdEncoding.EncodeToString([]byte(address))
		if _, ok := codes[key]; ok {
			return
		}
		if png := subscriptionQR(address); png != "" {
			codes[key] = png
		}
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	path := r.URL.EscapedPath()
	add(scheme + "://" + r.Host + path)
	base, err := url.Parse(publicBase)
	if err == nil && base.Host != "" && base.User == nil && (base.Scheme == "https" || base.Scheme == "http") {
		client := path[strings.LastIndexByte(path, '/')+1:]
		add(base.Scheme + "://" + base.Host + strings.TrimRight(base.EscapedPath(), "/") + "/" + client)
	}
	return codes
}

func subscriptionQR(address string) string {
	if address == "" {
		return ""
	}
	png, err := qrcode.Encode(address, qrcode.Medium, 300)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(png)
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
