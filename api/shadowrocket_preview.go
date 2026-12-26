package api

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/sub"
	"github.com/gin-gonic/gin"
)

const shadowrocketPreviewAction = "shadowrocketPreview"

var shadowrocketInspectID = regexp.MustCompile(`^sub\.[0-9a-f]{64}$`)

type shadowrocketPreviewRequest struct {
	id              uint
	policy, inspect string
	draft           *sub.ShadowrocketDraft
	check           *string
}

// Parse only the body. API v2 must revalidate the token after reading the
// complete form and before evaluating a policy or inspecting a provider.
func readShadowrocketPreview(c *gin.Context) shadowrocketPreviewRequest {
	c.Header("Cache-Control", "private, no-store")
	// The policy and template can each occupy 512 KiB before form encoding.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	if c.Request.URL.RawQuery != "" || !parsePreviewForm(c) {
		return shadowrocketPreviewRequest{}
	}
	form := c.Request.PostForm
	if len(form) == 1 && len(form["checkTemplate"]) == 1 {
		return shadowrocketPreviewRequest{check: &form["checkTemplate"][0]}
	}
	draft, ok := previewRoutes(form)
	if !ok {
		return shadowrocketPreviewRequest{}
	}
	id, err := strconv.ParseUint(form.Get("id"), 10, 32)
	if err != nil || id == 0 {
		return shadowrocketPreviewRequest{}
	}
	inspect := form.Get("inspect")
	if inspect != "" && !shadowrocketInspectID.MatchString(inspect) {
		return shadowrocketPreviewRequest{}
	}
	return shadowrocketPreviewRequest{id: uint(id), policy: form.Get("policy"), inspect: inspect, draft: draft}
}

func previewRoutes(form url.Values) (*sub.ShadowrocketDraft, bool) {
	routes := 0
	for key, values := range form {
		if len(values) != 1 || (key != "template" && strings.TrimSpace(values[0]) == "") {
			return nil, false
		}
		switch key {
		case "id", "policy", "inspect":
			continue
		case "template", "chains", "warpOnly":
			routes++
		default:
			return nil, false
		}
	}
	if routes == 0 {
		return nil, true
	}
	if routes != 3 {
		return nil, false
	}
	return &sub.ShadowrocketDraft{
		Template: form.Get("template"), Chains: form.Get("chains"), WarpOnly: form.Get("warpOnly"),
	}, true
}

func parsePreviewForm(c *gin.Context) bool {
	switch c.ContentType() {
	case gin.MIMEPOSTForm:
		return c.Request.ParseForm() == nil
	case gin.MIMEMultipartPOSTForm:
		m, err := c.MultipartForm()
		return err == nil && len(m.File) == 0
	default:
		return false
	}
}

func (r shadowrocketPreviewRequest) reply(c *gin.Context) {
	if r.check != nil {
		if _, err := service.RenderShadowrocketRules(*r.check, ""); err == nil {
			_, _, line := service.ShadowrocketFilterRoutes(*r.check, nil)
			jsonObj(c, gin.H{"line": line}, nil)
			return
		}
	}
	if r.id == 0 {
		jsonObj(c, sub.ShadowrocketFilterInfo{Problem: "filter"}, nil)
		return
	}
	jsonObj(c, sub.PreviewShadowrocketDraft(r.id, r.policy, r.inspect, r.draft), nil)
}
