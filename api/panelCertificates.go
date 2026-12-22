package api

import (
	"encoding/json"
	"net/http"

	"github.com/alireza0/s-ui/nodes"
	"github.com/gin-gonic/gin"
)

func registerCertificateRoutes(g *gin.RouterGroup) {
	const path = "/panel-certificates"
	g.GET(path, func(c *gin.Context) {
		rows, err := nodes.PanelCertificates()
		jsonObj(c, rows, err)
	})
	g.POST(path, func(c *gin.Context) {
		var req nodes.PanelRequest
		err := json.Unmarshal([]byte(c.Request.FormValue("data")), &req)
		if err == nil {
			err = nodes.PanelOperation(c.Request.Context(), req)
		}
		if err == nil {
			jsonObj(c, nil, nil)
			return
		}
		reason := map[string]string{"panel_dns_conflict": "conflict", "panel_certificate_busy": "busy", "panel_certificate_dns": "dns"}[err.Error()]
		if reason == "" {
			reason = "retry"
		}
		c.JSON(http.StatusOK, Msg{Success: false, Obj: reason})
	})
}
