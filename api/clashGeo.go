package api

import (
	"fmt"
	"github.com/alireza0/s-ui/sub"
	"github.com/gin-gonic/gin"
	"net/http"
	"strings"
)

type clashGeoRequest struct {
	IP       string   `json:"ip" form:"ip"`
	SourceIP string   `json:"sourceIP" form:"sourceIP"`
	Domain   string   `json:"domain" form:"domain"`
	Sites    []string `json:"sites" form:"sites"`
}

func (a *ApiService) ClashGeo(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var req clashGeoRequest
	if err := c.ShouldBind(&req); err != nil || len(req.IP) > 64 || len(req.SourceIP) > 64 || len(req.Domain) > 253 || len(req.Sites) > 32 {
		jsonObj(c, nil, fmt.Errorf("invalid geographic lookup"))
		return
	}
	for _, site := range req.Sites {
		if len(site) > 128 || strings.ContainsAny(site, "\r\n\x00") {
			jsonObj(c, nil, fmt.Errorf("invalid geographic lookup"))
			return
		}
	}
	result := sub.LookupClashGeo(req.IP, req.SourceIP, req.Domain, req.Sites)
	jsonObj(c, result, nil)
}
