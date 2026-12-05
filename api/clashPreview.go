package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/alireza0/s-ui/sub"
	"github.com/gin-gonic/gin"
)

type clashPreviewRequest struct {
	Client          string `json:"client" form:"client"`
	Template        string `json:"template" form:"template"`
	NoDefaultGroups bool   `json:"noDefaultGroups" form:"noDefaultGroups"`
	SupportAll      bool   `json:"supportAll" form:"supportAll"`
	DefaultUDP      bool   `json:"defaultUDP" form:"defaultUDP"`
}

// ClashPreview is only exposed through the authenticated panel API.
func (a *ApiService) ClashPreview(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	var req clashPreviewRequest
	if err := c.ShouldBind(&req); err != nil {
		jsonObj(c, nil, fmt.Errorf("invalid preview request"))
		return
	}
	if strings.TrimSpace(req.Client) == "" || len(req.Template) > 2<<20 {
		jsonObj(c, nil, fmt.Errorf("client is required and template must not exceed 2 MiB"))
		return
	}
	result, err := (&sub.ClashService{}).PreviewClash(req.Client, req.Template, sub.ClashGenerationOptions{
		NoDefaultGroups: req.NoDefaultGroups,
		SupportAll:      req.SupportAll,
		DefaultUDP:      req.DefaultUDP,
	})
	if err != nil {
		// Do not return or log parser fragments containing subscription credentials.
		jsonObj(c, nil, fmt.Errorf("unable to generate Clash preview; check client and YAML"))
		return
	}
	groups, inspectionErr := sub.InspectClashGroups(result)
	jsonObj(c, gin.H{"yaml": result, "groups": groups, "inspectionAvailable": inspectionErr == nil}, nil)
}
