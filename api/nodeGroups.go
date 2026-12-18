package api

import (
	"encoding/json"

	"github.com/alireza0/s-ui/nodes"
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
	savedNodeBundle(c)
}
