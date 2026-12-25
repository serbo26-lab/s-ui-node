package api

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/sub"
	"github.com/gin-gonic/gin"
)

const shadowrocketPreviewAction = "shadowrocketPreview"

var shadowrocketInspectID = regexp.MustCompile(`^sub\.[0-9a-f]{64}$`)

type shadowrocketPreviewRequest struct {
	id              uint
	policy, inspect string
}

// Parse only the body. API v2 must revalidate the token after reading the
// complete form and before evaluating a policy or inspecting a provider.
func readShadowrocketPreview(c *gin.Context) shadowrocketPreviewRequest {
	c.Header("Cache-Control", "private, no-store")
	// A policy can occupy 512 KiB before form encoding.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	if !parsePreviewForm(c) {
		return shadowrocketPreviewRequest{}
	}
	form := c.Request.PostForm
	for key, values := range form {
		if (key != "id" && key != "policy" && key != "inspect") || len(values) != 1 || strings.TrimSpace(values[0]) == "" {
			return shadowrocketPreviewRequest{}
		}
	}
	id, err := strconv.ParseUint(form.Get("id"), 10, 32)
	if err != nil || id == 0 || c.Request.URL.RawQuery != "" {
		return shadowrocketPreviewRequest{}
	}
	inspect := form.Get("inspect")
	if inspect != "" && !shadowrocketInspectID.MatchString(inspect) {
		return shadowrocketPreviewRequest{}
	}
	return shadowrocketPreviewRequest{id: uint(id), policy: form.Get("policy"), inspect: inspect}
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
	if r.id == 0 {
		jsonObj(c, sub.ShadowrocketFilterInfo{Problem: "filter"}, nil)
		return
	}
	jsonObj(c, sub.ShadowrocketFilterPreview(r.id, r.policy, r.inspect), nil)
}
