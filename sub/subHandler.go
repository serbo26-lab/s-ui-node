package sub

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/service"

	"github.com/gin-gonic/gin"
)

type SubHandler struct {
	service.SettingService
	SubService
	JsonService
	ClashService
	customHeaders []customHeader
}

func NewSubHandler(g *gin.RouterGroup, customHeaders ...customHeader) {
	a := &SubHandler{customHeaders: customHeaders}
	a.initRouter(g)
}

func (s *SubHandler) initRouter(g *gin.RouterGroup) {
	g.GET("/:subid", s.subs)
	g.HEAD("/:subid", s.subHeaders)
	g.GET("/:subid/shadowrocket.conf", s.shadowrocketRules)
	g.HEAD("/:subid/shadowrocket.conf", s.shadowrocketRules)
	g.GET("/:subid/shadowrocket/install", s.shadowrocketInstall)
	g.HEAD("/:subid/shadowrocket/install", s.shadowrocketInstall)
}

func (s *SubHandler) subs(c *gin.Context) {
	subId := c.Param("subid")
	format, isFormat := c.GetQuery("format")
	if importFormat(format) {
		s.importPage(c, format)
		return
	}
	if !isFormat {
		c.Writer.Header().Add("Vary", "User-Agent")
		format = formatForUserAgent(c.Request.UserAgent())
		if format == "" {
			format = model.SubscriptionPlain
		}
	}
	if format == model.SubscriptionShadowrocket {
		s.shadowrocketSubscription(c)
		return
	}
	client, err := s.SubService.getClientBySubId(subId)
	if err != nil {
		subscriptionFailure(c, err)
		return
	}
	result, headers, err := s.renderSubscription(client, format, isFormat)
	if err != nil || result == nil {
		subscriptionFailure(c, err)
		return
	}
	s.addHeaders(c, headers)
	c.String(200, *result)
	recordSuccessfulFetch(client, format)
}

func (s *SubHandler) renderSubscription(client *model.Client, format string, explicit bool) (*string, []string, error) {
	switch format {
	case model.SubscriptionJSON, model.SubscriptionClash:
		inbounds, err := subscriptionInbounds(client)
		if err != nil {
			return nil, nil, err
		}
		if format == model.SubscriptionJSON {
			return s.JsonService.renderJSON(client, inbounds)
		}
		return s.ClashService.renderClash(client, inbounds)
	case model.SubscriptionHapp:
		return s.SubService.renderLinks(client, happLinks)
	case model.SubscriptionPlain:
		if !explicit { // plain is the existing UA fallback, not a new URL
			return s.SubService.renderLinks(client, nil)
		}
	}
	return nil, nil, errNoActiveSubscription
}

// Used by successful configuration GET handlers; not by HEAD, preview,
// installation pages or failed generation.
func recordSuccessfulFetch(client *model.Client, format string) {
	if err := database.RecordSubscriptionFetch(database.GetDB(), client, format, time.Now().Unix()); err != nil {
		logger.Warning("subscription fetch history unavailable")
	}
}

// All unavailable subscriptions have the same public response. Keep real
// storage and generation failures visible without logging subscription IDs.
func subscriptionFailure(c *gin.Context, err error) {
	if err != nil && !errors.Is(err, errNoActiveSubscription) {
		logger.Error(err)
	}
	c.String(400, "Error!")
}

func (s *SubHandler) subHeaders(c *gin.Context) {
	if format := c.Query("format"); importFormat(format) {
		s.importPage(c, format)
		return
	}
	if c.Query("format") == model.SubscriptionShadowrocket {
		s.shadowrocketSubscription(c)
		return
	}
	subId := c.Param("subid")
	client, err := s.SubService.getClientBySubId(subId)
	if err != nil {
		subscriptionFailure(c, err)
		return
	}

	headers := s.SubService.getClientHeaders(client)
	s.addHeaders(c, headers)

	c.Status(200)
}

func (s *SubHandler) addHeaders(c *gin.Context, headers []string) {
	// Custom headers from the settings are part of a subscription, so they
	// are written here, next to the built-in ones, and not for the whole
	// engine: there they were also sent with the 403 of the domain check
	// and with the 404/400 for an unknown path or client. They come first
	// so that a built-in header below still wins over one of the same name.
	for _, h := range s.customHeaders {
		c.Writer.Header().Set(h.key, h.value)
	}
	c.Writer.Header().Set("Subscription-Userinfo", headers[0])
	c.Writer.Header().Set("Profile-Update-Interval", headers[1])
	c.Writer.Header().Set("Profile-Title", headers[2])
	c.Writer.Header().Set("Content-Disposition", contentDispositionHeader(headers[2]))
}

func contentDispositionHeader(name string) string {
	filename := strings.TrimSpace(name)
	if filename == "" {
		filename = "subscription"
	}

	return fmt.Sprintf("attachment; filename=\"%s\"; filename*=UTF-8''%s", asciiSafeFilename(filename), rfc5987Encode(filename))
}

func asciiSafeFilename(filename string) string {
	var builder strings.Builder
	for _, r := range filename {
		switch {
		case r == '"' || r == '\\':
			builder.WriteByte('_')
		case r >= 0x20 && r <= 0x7e:
			builder.WriteRune(r)
		}
	}

	fallback := strings.TrimSpace(builder.String())
	if fallback == "" {
		return "subscription"
	}

	return fallback
}

func rfc5987Encode(filename string) string {
	const hex = "0123456789ABCDEF"

	var builder strings.Builder
	for _, b := range []byte(filename) {
		if isRFC5987AttrChar(b) {
			builder.WriteByte(b)
			continue
		}

		builder.WriteByte('%')
		builder.WriteByte(hex[b>>4])
		builder.WriteByte(hex[b&0x0f])
	}

	return builder.String()
}

func isRFC5987AttrChar(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z':
		return true
	case b >= 'A' && b <= 'Z':
		return true
	case b >= '0' && b <= '9':
		return true
	}

	switch b {
	case '!', '#', '$', '&', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	default:
		return false
	}
}
