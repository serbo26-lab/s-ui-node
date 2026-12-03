package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/alireza0/s-ui/nodes"
	"github.com/gin-gonic/gin"
)

func (a *ApiService) SaveNodeWebsite(c *gin.Context, actor string) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var request nodes.WebsiteRequest
	data := c.Request.FormValue("data")
	if len(data) == 0 || len(data) > 4096 || json.Unmarshal([]byte(data), &request) != nil {
		jsonObj(c, nil, errors.New("node_settings_version_conflict"))
		return
	}
	jsonObj(c, nil, nodes.SaveWebsite(c.Request.Context(), request, actor))
}
