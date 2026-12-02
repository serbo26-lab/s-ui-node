package api

import (
	"encoding/json"
	"time"

	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/service"
	"github.com/gin-gonic/gin"
)

func (a *ApiService) SaveNodeGroups(c *gin.Context, actor string) {
	var request nodes.NodeGroupsRequest
	if err := json.Unmarshal([]byte(c.Request.FormValue("data")), &request); err != nil {
		jsonObj(c, nil, err)
		return
	}
	if err := nodes.SaveNodeGroups(request, actor); err != nil {
		jsonObj(c, nil, err)
		return
	}
	service.LastUpdate = time.Now().Unix()
	bundle, err := nodes.Bundle()
	jsonObj(c, bundle, err)
}
