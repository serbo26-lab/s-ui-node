package sub

import (
	"bytes"
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
)

type ShadowrocketInfo struct {
	Servers  string   `json:"servers,omitempty"`
	Rules    string   `json:"rules,omitempty"`
	Install  string   `json:"install,omitempty"`
	Problem  string   `json:"problem,omitempty"`
	Issues   []string `json:"issues,omitempty"`
	Count    int      `json:"count"`
	Deferred int      `json:"deferred,omitempty"`
	Excluded int      `json:"excluded,omitempty"`
}

func shadowrocketClient(id uint) (*model.Client, error) {
	var client model.Client
	if id == 0 || database.GetDB().Where("id = ?", id).Take(&client).Error != nil || !client.HasAccessAt(time.Now().Unix()) {
		return nil, errNoActiveSubscription
	}
	return &client, nil
}

func shadowrocketLinks(cfg service.ShadowrocketSettings, client *model.Client) ShadowrocketInfo {
	if client.Name == "" || strings.ContainsAny(client.Name, "/\\\r\n") || client.Name == "." || client.Name == ".." {
		return ShadowrocketInfo{Problem: "name"}
	}
	path := cfg.Base + url.PathEscape(client.Name)
	result := ShadowrocketInfo{Servers: path + "?format=shadowrocket", Install: path + "/shadowrocket/install"}
	if strings.TrimSpace(cfg.Template) != "" {
		token, err := (&service.SettingService{}).ShadowrocketRuleID(client)
		if err != nil {
			return ShadowrocketInfo{Problem: "unavailable"}
		}
		result.Rules = cfg.Base + token + "/shadowrocket.conf"
	}
	return result
}

// Admin only. External subscription downloads are deferred to the actual
// server-list request. No previews, HEADs or refreshes register a device.
func ShadowrocketPreview(id uint) ShadowrocketInfo {
	cfg, err := (&service.SettingService{}).ShadowrocketSettings()
	switch {
	case errors.Is(err, service.ErrShadowrocketCert):
		return ShadowrocketInfo{Problem: "certificate"}
	case err != nil:
		return ShadowrocketInfo{Problem: "base"}
	case !cfg.Enabled:
		return ShadowrocketInfo{Problem: "disabled"}
	}
	client, err := shadowrocketClient(id)
	if err != nil {
		return ShadowrocketInfo{Problem: "access"}
	}
	result := shadowrocketLinks(cfg, client)
	apps, err := (&service.SettingService{}).EnabledImportApps()
	if _, enabled := apps[service.ShadowrocketApp]; err != nil || !enabled {
		result.Install = ""
	}
	list, err := shadowrocketServers(client, false)
	if err != nil {
		return ShadowrocketInfo{Problem: "unavailable"}
	}
	if !list.responseCurrent(client, cfg) {
		return ShadowrocketInfo{Problem: "unavailable"}
	}
	if !list.usable(cfg) {
		if !list.rulesCovered(cfg.Template) {
			list.note("rules", "filter.target")
		}
		return ShadowrocketInfo{Problem: "access", Deferred: list.filter.deferred, Excluded: list.filter.excluded, Issues: list.issues}
	}
	result.Deferred = list.filter.deferred
	result.Excluded = list.filter.excluded
	result.Count = len(list.Proxies)
	result.Issues = list.issues
	return result
}

func subscriptionPrivacy(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Robots-Tag", "noindex, nofollow")
	c.Header("X-Frame-Options", "DENY")
}

func (s *SubHandler) shadowrocketRequest(c *gin.Context) (service.ShadowrocketSettings, *model.Client, bool) {
	subscriptionPrivacy(c)
	cfg, err := s.SettingService.ShadowrocketSettings()
	if err == nil && cfg.Enabled {
		client, e := s.SubService.getClientBySubId(c.Param("subid"))
		if e == nil {
			return cfg, client, true
		}
	}
	subscriptionFailure(c, errNoActiveSubscription)
	return cfg, nil, false
}

// A remote list can take seconds to answer. Recheck access after the wait
// and reject a stale snapshot instead of mixing two client revisions.
func srClientCurrent(first *model.Client) bool {
	current, err := shadowrocketClient(first.Id)
	if err != nil || current.Name != first.Name || current.CreatedAt != first.CreatedAt || current.Group != first.Group {
		return false
	}
	// A partial group withdrawal can advance only the assignment revision.
	if current.NodeGeneration != first.NodeGeneration || current.NodeAssignmentRevision != first.NodeAssignmentRevision {
		return false
	}
	return bytes.Equal(first.Inbounds, current.Inbounds) &&
		bytes.Equal(first.Config, current.Config) && bytes.Equal(first.Links, current.Links)
}

func (s *SubHandler) shadowrocketSubscription(c *gin.Context) {
	cfg, client, ok := s.shadowrocketRequest(c)
	if !ok {
		return
	}
	var body []byte
	if c.Request.Method == http.MethodGet {
		list, err := shadowrocketServers(client, true)
		// Inactive assignments and pending registrations may legitimately
		// produce an empty list. A failed conversion must not clear a client.
		if err != nil || !list.usable(cfg) || (list.conversionFailed && len(list.Proxies) == 0) {
			subscriptionFailure(c, errNoActiveSubscription)
			return
		}
		body, err = list.yaml()
		if err != nil || !list.responseCurrent(client, cfg) {
			subscriptionFailure(c, errNoActiveSubscription)
			return
		}
	} else if !srDocumentAllowed(client, cfg) {
		subscriptionFailure(c, errNoActiveSubscription)
		return
	}
	headers := s.SubService.getClientHeaders(client)
	title := "base64:" + base64.StdEncoding.EncodeToString([]byte(headers[2]))
	c.Header("Subscription-Userinfo", headers[0])
	c.Header("Profile-Update-Interval", headers[1])
	c.Header("Profile-Title", title)
	c.Header("Subscription-Title", title)
	c.Header("Content-Disposition", shadowrocketDisposition(headers[2]))
	c.Data(200, "text/plain; charset=utf-8", body)
	if c.Request.Method == http.MethodGet {
		recordSuccessfulFetch(client, model.SubscriptionShadowrocket)
	}
}

// Changing only the WARP-only flag need not change the client row. Verify
// the policy used to filter direct publication before returning a GET.
func (l *shadowrocketList) publicationCurrent(client *model.Client) bool {
	now, err := nodes.StrictWarpOnlyNodeIDs(database.GetDB(), client.Group)
	if err != nil {
		return false
	}
	for node, restricted := range l.warpOnly {
		if now[node] != restricted {
			return false
		}
	}
	return true
}

func (s *SubHandler) shadowrocketRules(c *gin.Context) {
	subscriptionPrivacy(c)
	body, err := s.rulesFor(c.Param("subid"))
	if err != nil {
		subscriptionFailure(c, errNoActiveSubscription)
		return
	}
	c.Header("Content-Disposition", contentDispositionHeader("Shadowrocket.conf"))
	if c.Request.Method == http.MethodHead {
		c.Status(200)
		return
	}
	c.Data(200, "text/plain; charset=utf-8", []byte(body))
}

func (s *SubHandler) rulesFor(token string) (string, error) {
	raw, _, ok := strings.Cut(token, ".")
	id, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || !ok {
		return "", errNoActiveSubscription
	}
	client, err := shadowrocketClient(uint(id))
	if err != nil {
		return "", err
	}
	want, err := s.SettingService.ShadowrocketRuleID(client)
	if err != nil || !hmac.Equal([]byte(token), []byte(want)) {
		return "", errNoActiveSubscription
	}
	cfg, err := s.SettingService.ShadowrocketSettings()
	if err != nil || !cfg.Enabled || strings.TrimSpace(cfg.Template) == "" || !srDocumentAllowed(client, cfg) {
		return "", errNoActiveSubscription
	}
	return service.RenderShadowrocketRules(cfg.Template, cfg.Base+want+"/shadowrocket.conf")
}

// Strip the extension before choosing a fallback. A Cyrillic title can
// otherwise leave just ".yaml" in the ASCII parameter.
func shadowrocketDisposition(title string) string {
	name := strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\':
			return '_'
		case !unicode.IsPrint(r):
			return -1
		default:
			return r
		}
	}, title)
	full := srFilenameStem(name)
	ascii := strings.Map(func(r rune) rune {
		switch {
		case r > 126:
			return -1
		case strings.ContainsRune(`";%:*?<>|`, r):
			return '_'
		default:
			return r
		}
	}, full)
	return fmt.Sprintf("inline; filename=\"%s.yaml\"; filename*=UTF-8''%s", srFilenameStem(ascii), rfc5987Encode(full+".yaml"))
}

func srFilenameStem(value string) string {
	const suffix = ".yaml"
	for {
		value = strings.TrimRightFunc(value, func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
		if len(value) < len(suffix) || !strings.EqualFold(value[len(value)-len(suffix):], suffix) {
			break
		}
		value = value[:len(value)-len(suffix)]
	}
	value = strings.TrimLeft(value, ". ")
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || r > 127 && unicode.IsSymbol(r) {
			return value
		}
	}
	return "subscription"
}
